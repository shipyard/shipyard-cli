package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// fakeGateway refuses every request the way kube-gateway does, and records
// how each one tried to connect.
type fakeGateway struct {
	mu       sync.Mutex
	attempts []string
	code     int
	message  string
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	kind := "spdy"
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		kind = "websocket"
	}
	g.mu.Lock()
	g.attempts = append(g.attempts, r.Method+" "+kind)
	g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(g.code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"kind": "Status", "apiVersion": "v1", "status": "Failure",
		"message": g.message, "reason": http.StatusText(g.code), "code": g.code,
	})
}

func (g *fakeGateway) Attempts() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.attempts...)
}

func execURL(t *testing.T, server string) *url.URL {
	t.Helper()
	u, err := url.Parse(server + "/api/v1/namespaces/app-ns/pods/web-0/exec?command=sh&stdout=true")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestExecTriesWebSocketsThenSPDY(t *testing.T) {
	t.Setenv(websocketsEnv, "")
	gw := &fakeGateway{code: http.StatusForbidden, message: "Shipyard denied this request: access revoked, port forwarding off, or not allowed"}
	srv := httptest.NewServer(gw)
	defer srv.Close()

	exec, err := newExecutor(&rest.Config{Host: srv.URL}, execURL(t, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	err = explainAccessError(exec.StreamWithContext(context.Background(), remotecommand.StreamOptions{Stdout: &strings.Builder{}}))

	if got, want := strings.Join(gw.Attempts(), ", "), "GET websocket, POST spdy"; got != want {
		t.Fatalf("attempts = %q, want %q", got, want)
	}
	var access *AccessError
	if !errors.As(err, &access) {
		t.Fatalf("err = %v, want an AccessError", err)
	}
	if !strings.Contains(err.Error(), "Shipyard denied this request") || access.Hint != hintDenied {
		t.Fatalf("err = %q, want the gateway's message and the denied hint", err)
	}
}

func TestExecUsesOnlySPDYWhenWebSocketsAreOff(t *testing.T) {
	t.Setenv(websocketsEnv, "false")
	gw := &fakeGateway{code: http.StatusForbidden, message: "Shipyard denied this request"}
	srv := httptest.NewServer(gw)
	defer srv.Close()

	exec, err := newExecutor(&rest.Config{Host: srv.URL}, execURL(t, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	_ = exec.StreamWithContext(context.Background(), remotecommand.StreamOptions{Stdout: &strings.Builder{}})

	if got, want := strings.Join(gw.Attempts(), ", "), "POST spdy"; got != want {
		t.Fatalf("attempts = %q, want %q", got, want)
	}
}

func TestPortForwardTriesWebSocketsThenSPDY(t *testing.T) {
	t.Setenv(websocketsEnv, "")
	gw := &fakeGateway{code: http.StatusTooManyRequests, message: "too many open sessions"}
	srv := httptest.NewServer(gw)
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/api/v1/namespaces/app-ns/pods/web-0/portforward")

	dialer, err := newPortForwardDialer(&rest.Config{Host: srv.URL}, u)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = dialer.Dial("portforward.k8s.io")
	err = explainAccessError(err)

	if got, want := strings.Join(gw.Attempts(), ", "), "GET websocket, POST spdy"; got != want {
		t.Fatalf("attempts = %q, want %q", got, want)
	}
	var access *AccessError
	if !errors.As(err, &access) || access.Hint != hintBusy {
		t.Fatalf("err = %v, want an AccessError with the busy hint", err)
	}
}

func TestExplainAccessError(t *testing.T) {
	gr := schema.GroupResource{Resource: "pods"}
	tests := []struct {
		name string
		err  error
		hint string
	}{
		{"gateway: moved is only a retry", errors.New("the environment moved: run the command again"), hintRunAgain},
		{"gateway: token refused", errors.New("Shipyard kube token refused: fetch a new kubeconfig"), hintNewToken},
		{"gateway: denied", fmt.Errorf("listing pods: %w", errors.New("Shipyard denied this request: access revoked")), hintDenied},
		{"gateway: too many sessions", errors.New("too many open sessions"), hintBusy},
		{"gateway: core unreachable", errors.New("Shipyard can't check access right now; try again shortly"), hintLater},
		{"gateway: cluster unreachable", errors.New("the environment's cluster can't be reached"), hintLater},
		{"cluster: forbidden", apierrors.NewForbidden(gr, "web-0", errors.New("rbac")), hintDenied},
		{"cluster: unauthorized", apierrors.NewUnauthorized("expired"), hintNewToken},
		{"anything else", apierrors.NewNotFound(gr, "web-0"), ""},
		{"not a refusal", errors.New("connection reset by peer"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := explainAccessError(tt.err)
			var access *AccessError
			if tt.hint == "" {
				if err != tt.err {
					t.Fatalf("err = %v, want it unchanged", err)
				}
				return
			}
			if !errors.As(err, &access) || access.Hint != tt.hint {
				t.Fatalf("err = %v, want hint %q", err, tt.hint)
			}
			if !errors.Is(err, tt.err) || !strings.HasPrefix(err.Error(), tt.err.Error()) {
				t.Fatalf("err = %q, want it to keep %q", err, tt.err)
			}
			if again := explainAccessError(err); again != err {
				t.Fatalf("explained twice: %q", again)
			}
		})
	}
	if explainAccessError(nil) != nil {
		t.Fatal("nil should stay nil")
	}
}
