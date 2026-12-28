package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/shipyard/shipyard-cli/pkg/requests"
)

func overlayTrafficOutput(t *testing.T, body string) (string, *recordingRequester) {
	t.Helper()
	rec := &recordingRequester{resp: []byte(body)}
	out, err := newFailureTool(rec, "get_overlay_traffic").Execute(context.Background(), json.RawMessage(`{"environment_id":"env-123"}`))
	if err != nil {
		t.Fatal(err)
	}
	return out, rec
}

func TestOverlayTraffic(t *testing.T) {
	out, rec := overlayTrafficOutput(t, `{"data":{"status":"ok","since":"2026-12-24T09:00:00Z","paths":[
	  {"caller":{"repo":"a/b","name":"catalog"},"callee":{"repo":"a/b","name":"api"},"connections":false,"count":3,"lost":2,"maybe_lost":0,"last_at":"2026-12-24T10:00:00Z","measured":true,"caller_shared":true},
	  {"caller":{"repo":"a/b","name":"web"},"callee":{"repo":"a/c","name":"cart"},"connections":false,"count":1,"lost":1,"maybe_lost":0,"last_at":null,"measured":true,"caller_shared":false},
	  {"caller":{"repo":"a/b","name":"web"},"callee":{"repo":"a/b","name":"api"},"connections":false,"count":0,"lost":0,"maybe_lost":0,"last_at":null,"measured":false},
	  {"caller":{"repo":"a/b","name":"api"},"callee":{"repo":"a/b","name":"db"},"connections":true,"count":1,"lost":0,"maybe_lost":0,"last_at":null,"measured":true},
	  {"caller":{"repo":"a/b","name":"jobs"},"callee":{"repo":"a/b","name":"api"},"connections":false,"count":0,"lost":0,"maybe_lost":0,"last_at":null,"measured":true},
	  {"caller":null,"callee":{"repo":"a/b","name":"api"},"connections":false,"count":0,"lost":0,"maybe_lost":4,"last_at":null,"measured":true}
	],"not_reached":[{"repo":"a/b","name":"pricing"}]}}`)

	if rec.method != "GET" || !strings.Contains(rec.uri, "environment/env-123/overlay-traffic") || !strings.Contains(rec.uri, "org=acme") {
		t.Fatalf("unexpected request %s %s", rec.method, rec.uri)
	}
	for _, want := range []string{
		"WARNING: catalog doesn't pass on the `baggage` header. 2 requests from it to api arrived without",
		// The baseline's caller is copied; of one that runs here already, the callee
		`Make catalog pass the header on, or have this environment run its own catalog: call preview_overlay, then update_overlay, with services [{"name": "catalog", "repo": "a/b", "choice": "copy"}].`,
		`Make web pass the header on, or have this environment run its own cart: call preview_overlay, then update_overlay, with services [{"name": "cart", "repo": "a/c", "choice": "copy"}].`,
		"reached it since this build was deployed: pricing. Don't report",
		"counted since 2026-12-24T09:00:00Z:\n",
		"- catalog -> api: 3 requests, last at 2026-12-24T10:00:00Z; 2 without the header\n",
		"- web -> api: not measured (this environment runs both)\n",
		"- api -> db: 1 connection\n",
		"- jobs -> api: none from this environment yet\n",
		"- an unknown caller -> api: 4 without the header that may have been another environment's\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// Only an answer with counts may read as good news
func TestOverlayTrafficWithoutCounts(t *testing.T) {
	for body, want := range map[string]string{
		`{"data":null}`: "shares no services",
		`{"data":{"status":"ok","since":null,"paths":[],"not_reached":[]}}`: "No request is known to have missed",
		`{"data":{"status":"not_running"}}`:                                 "isn't running",
		`{"data":{"status":"not_measured"}}`:                                "doesn't show whether",
		`{"data":{"status":"unavailable"}}`:                                 "doesn't show whether",
		`{"data":{"status":"something_new"}}`:                               "doesn't show whether",
	} {
		if out, _ := overlayTrafficOutput(t, body); !strings.Contains(out, want) {
			t.Errorf("%s: missing %q in %q", body, want, out)
		}
	}
}

func TestOverlayTrafficNeedsAnEnvironment(t *testing.T) {
	rec := &recordingRequester{}
	if _, err := newFailureTool(rec, "get_overlay_traffic").Execute(context.Background(), json.RawMessage(`{}`)); err == nil || rec.uri != "" {
		t.Errorf("err = %v, request %q", err, rec.uri)
	}
}

func runOverlayTool(t *testing.T, rec *recordingRequester, name, params string) (string, string, error) {
	t.Helper()
	out, err := newFailureTool(rec, name).Execute(context.Background(), json.RawMessage(params))
	sent, _ := json.Marshal(rec.body)
	return out, string(sent), err
}

func TestUpdateOverlaySendsWhatItWasGiven(t *testing.T) {
	rec := &recordingRequester{resp: []byte(`{"data":{"available":true,"is_pr":true,"services":[]},"rebuild_queued":true}`)}
	out, sent, err := runOverlayTool(t, rec, "update_overlay", `{"environment_id":"env-123","rebuild":true,"separate_data":true,
	  "services":[{"name":"redis","choice":"copy"},{"name":"web","repo":"a/b","choice":"default"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rec.method != "PATCH" || !strings.Contains(rec.uri, "environment/env-123/overlay?org=acme") {
		t.Errorf("unexpected request %s %s", rec.method, rec.uri)
	}
	if want := `{"rebuild":true,"separate_data":true,"services":[{"name":"redis","choice":"copy"},{"name":"web","repo":"a/b","choice":null}]}`; sent != want {
		t.Errorf("sent %s, want %s", sent, want)
	}
	if !strings.Contains(out, "A rebuild of this pull request is queued") {
		t.Errorf("unexpected output %q", out)
	}
}

func TestPreviewOverlaySavesNothing(t *testing.T) {
	rec := &recordingRequester{resp: []byte(`{"data":{"full":null,"run":[{"repo":"a/b","name":"redis","reason":"setting"}],"shared":[{"repo":"a/b","name":"web"}]}}`)}
	out, _, err := runOverlayTool(t, rec, "preview_overlay", `{"environment_id":"env-123","services":[{"name":"redis","choice":"copy"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rec.method != "POST" || !strings.Contains(rec.uri, "/overlay/preview") {
		t.Errorf("unexpected request %s %s", rec.method, rec.uri)
	}
	if !strings.Contains(out, "run 1 of 2 services:\n- redis: setting\n") {
		t.Errorf("unexpected output %q", out)
	}
}

func TestOverlayToolErrors(t *testing.T) {
	for _, name := range []string{"get_overlay_settings", "preview_overlay", "update_overlay", "get_overlay_baseline", "refresh_overlay_baseline"} {
		rec := &recordingRequester{}
		if _, _, err := runOverlayTool(t, rec, name, `{}`); err == nil || rec.uri != "" {
			t.Errorf("%s without an environment: err = %v, request %q", name, err, rec.uri)
		}
	}
	rec := &recordingRequester{}
	if _, _, err := runOverlayTool(t, rec, "update_overlay", `{"environment_id":"env-123","services":[{"name":"redis"}]}`); err == nil || rec.uri != "" {
		t.Errorf("a service without a choice: err = %v, request %q", err, rec.uri)
	}
	// The API's reason is what the agent needs to fix its call
	rec.err = requests.NewAPIError(400, []byte(`{"errors":[{"title":"redis: the environment has no such service","status":400}]}`))
	_, _, err := runOverlayTool(t, rec, "update_overlay", `{"environment_id":"env-123","services":[{"name":"redis","choice":"copy"}]}`)
	if err == nil || !strings.Contains(err.Error(), "redis: the environment has no such service") {
		t.Errorf("err = %v", err)
	}
}

func TestUpdateOverlayWithoutAnAnswerIsNotToBeRetried(t *testing.T) {
	const params = `{"environment_id":"env-123","rebuild":true,"force_full":true}`
	for name, rec := range map[string]*recordingRequester{
		"slow":         {err: errors.New("timeout - server took too long to respond")},
		"cut off":      {err: errors.New("error reading response body: unexpected EOF")},
		"server error": {err: requests.NewAPIError(502, []byte("bad gateway"))},
		"not JSON":     {resp: []byte("<html>")},
	} {
		_, _, err := runOverlayTool(t, rec, "update_overlay", params)
		if err == nil || !strings.Contains(err.Error(), "may be saved") || strings.Contains(err.Error(), "retry") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// It certainly wasn't done
	_, _, err := runOverlayTool(t, &recordingRequester{err: requests.NewAPIError(403, []byte("forbidden"))}, "update_overlay", params)
	if err == nil || strings.Contains(err.Error(), "may be saved") {
		t.Errorf("refused: err = %v", err)
	}
	// Reading again is free
	_, _, err = runOverlayTool(t, &recordingRequester{err: errors.New("timeout - server took too long to respond")}, "preview_overlay", params)
	if err == nil || !strings.Contains(err.Error(), "retry in a few seconds") {
		t.Errorf("preview: err = %v", err)
	}
}

func TestOverlayBaselineTools(t *testing.T) {
	const env = `{"environment_id":"env-123"}`
	rec := &recordingRequester{resp: []byte(`{"data":null}`)}
	out, _, err := runOverlayTool(t, rec, "get_overlay_baseline", env)
	if err != nil || rec.method != "GET" || !strings.Contains(rec.uri, "environment/env-123/overlay/baseline?org=acme") || !strings.Contains(out, "aren't on") {
		t.Errorf("%s %s: %q, %v", rec.method, rec.uri, out, err)
	}
	rec = &recordingRequester{resp: []byte(`{"data":{"started":"base","build_uuid":"b"}}`)}
	out, _, err = runOverlayTool(t, rec, "refresh_overlay_baseline", env)
	if err != nil || rec.method != "POST" || !strings.Contains(rec.uri, "environment/env-123/overlay/baseline/refresh") || !strings.Contains(out, "is being built") {
		t.Errorf("%s %s: %q, %v", rec.method, rec.uri, out, err)
	}
	// It may have started a build: a retry could start another
	rec.err = errors.New("timeout - server took too long to respond")
	if _, _, err = runOverlayTool(t, rec, "refresh_overlay_baseline", env); err == nil || !strings.Contains(err.Error(), "get_build_history") {
		t.Errorf("err = %v", err)
	}
}

func TestOverlaySuggestionTools(t *testing.T) {
	rec := &recordingRequester{resp: []byte(`{"data":{}}`)}
	out, sent, err := runOverlayTool(t, rec, "decide_overlay_suggestion",
		`{"environment_id":"env-123","decision":"approve","repo":"a/b","folder":"docs","services":["api"]}`)
	if err != nil || rec.method != "POST" || !strings.Contains(rec.uri, "environment/env-123/overlay/suggestions?org=acme") ||
		sent != `{"folder":"docs","repo":"a/b","services":["api"]}` || !strings.Contains(out, "Approved") {
		t.Errorf("err = %v, sent %s %s %s, got %q", err, rec.method, rec.uri, sent, out)
	}
	rec = &recordingRequester{resp: []byte(`{"data":{"sent":true}}`)}
	if _, sent, err := runOverlayTool(t, rec, "test_overlay_headers", `{"environment_id":"env-123","paths":["/a"]}`); err != nil ||
		!strings.Contains(rec.uri, "/overlay/header-test") || sent != `{"paths":["/a"]}` {
		t.Errorf("err = %v, sent %s %s", err, rec.uri, sent)
	}
	for name, params := range map[string]string{
		"decide_overlay_suggestion": `{"environment_id":"env-123","decision":"approve","repo":"a/b"}`,
		"get_overlay_suggestions":   `{}`,
		"test_overlay_headers":      `{}`,
	} {
		rec := &recordingRequester{}
		if _, _, err := runOverlayTool(t, rec, name, params); err == nil || rec.uri != "" {
			t.Errorf("%s: err = %v, request %q", name, err, rec.uri)
		}
	}
}

func TestOverlayTrafficSaysWhatIsEncrypted(t *testing.T) {
	out, _ := overlayTrafficOutput(t, `{"data":{"status":"ok","paths":[{"caller":{"repo":"a/b","name":"web"},"callee":{"repo":"a/b","name":"api"},
	  "connections":true,"count":0,"measured":true,"encrypted":true}],"not_reached":[]}}`)
	if want := "- web -> api: over TLS, where the header can't be read: the baseline's api answers\n"; !strings.Contains(out, want) {
		t.Errorf("missing %q in %q", want, out)
	}
}
