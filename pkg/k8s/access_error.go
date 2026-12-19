package k8s

import (
	"errors"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// AccessError is a request the cluster, or Shipyard's Kubernetes gateway in
// front of it, refused. It keeps the server's message and says what to do next.
type AccessError struct {
	Err  error
	Hint string
}

func (e *AccessError) Error() string { return e.Err.Error() + "\n" + e.Hint }

func (e *AccessError) Unwrap() error { return e.Err }

const (
	hintRunAgain = "Run the command again."
	hintNewToken = "Run the command again to get new credentials. If it keeps failing, run `shipyard login`."
	hintDenied   = "Check that you can still open this environment (`shipyard get environment <id>`). " +
		"Port forwarding may be turned off for your org: ask an org admin."
	hintBusy  = "Close other exec, logs or port-forward sessions to this environment, then try again."
	hintLater = "Try again in a minute. If it keeps failing, contact Shipyard support."
)

// The gateway answers every refusal with a Kubernetes Status carrying one of
// these messages (kube-gateway's internal/gateway/gateway.go). A refused
// stream upgrade doesn't always reach us as a StatusError, so match the text.
// Order matters: "the environment moved" is a 403 that only needs a retry.
var gatewayHints = []struct{ message, hint string }{
	{"the environment moved", hintRunAgain},
	{"Shipyard kube token refused", hintNewToken},
	{"Shipyard denied this request", hintDenied},
	{"too many open sessions", hintBusy},
	{"Shipyard can't check access right now", hintLater},
	{"cluster can't be reached", hintLater},
}

// explainAccessError adds a next step to a refused request and returns any
// other error unchanged.
func explainAccessError(err error) error {
	if err == nil {
		return nil
	}
	var already *AccessError
	if errors.As(err, &already) {
		return err
	}
	text := err.Error()
	for _, g := range gatewayHints {
		if strings.Contains(text, g.message) {
			return &AccessError{Err: err, Hint: g.hint}
		}
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return err
	}
	switch status.Status().Code {
	case http.StatusUnauthorized:
		return &AccessError{Err: err, Hint: hintNewToken}
	case http.StatusForbidden:
		return &AccessError{Err: err, Hint: hintDenied}
	case http.StatusTooManyRequests:
		return &AccessError{Err: err, Hint: hintBusy}
	}
	return err
}
