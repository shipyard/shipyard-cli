package k8s

import (
	"net/http"
	"net/url"
	"os"
	"strconv"

	"k8s.io/apimachinery/pkg/util/httpstream" //nolint:staticcheck // portforward.New needs this Dialer
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"
	streamhttp "k8s.io/streaming/pkg/httpstream"
)

// websocketsEnv turns the WebSocket transport off when set to false, as a way
// out if a network in between breaks WebSockets but not SPDY.
const websocketsEnv = "SHIPYARD_KUBE_WEBSOCKETS"

// Kubernetes is replacing SPDY with WebSockets for exec and port-forward.
// Like kubectl, try WebSockets first and fall back to SPDY when the server
// (or a proxy in between) can't upgrade to them: clusters before 1.30 for
// exec, before 1.31 for port-forward. Once SPDY goes, these keep working.

func websocketsEnabled() bool {
	on, err := strconv.ParseBool(os.Getenv(websocketsEnv))
	return err != nil || on
}

// shouldFallBackToSPDY is kubectl's rule: the WebSocket upgrade failed, or
// gorilla/websocket can't dial through an https:// proxy. Since client-go
// 0.37 the WebSocket transports return k8s.io/streaming's UpgradeFailureError,
// which apimachinery's deprecated IsUpgradeFailure doesn't recognize.
func shouldFallBackToSPDY(err error) bool {
	return streamhttp.IsUpgradeFailure(err) || streamhttp.IsHTTPSProxyError(err)
}

// newExecutor streams an exec over WebSockets, falling back to SPDY.
func newExecutor(config *rest.Config, u *url.URL) (remotecommand.Executor, error) {
	spdyExec, err := remotecommand.NewSPDYExecutor(config, http.MethodPost, u)
	if err != nil || !websocketsEnabled() {
		return spdyExec, err
	}
	// The WebSocket upgrade is a GET; the API server accepts either method.
	wsExec, err := remotecommand.NewWebSocketExecutor(config, http.MethodGet, u.String())
	if err != nil {
		return nil, err
	}
	return remotecommand.NewFallbackExecutor(wsExec, spdyExec, shouldFallBackToSPDY)
}

// newPortForwardDialer tunnels port-forward's SPDY streams over a WebSocket,
// falling back to plain SPDY.
func newPortForwardDialer(config *rest.Config, u *url.URL) (httpstream.Dialer, error) {
	roundTripper, upgrader, err := spdy.RoundTripperFor(config)
	if err != nil {
		return nil, err
	}
	spdyDialer := spdy.NewDialer(upgrader, &http.Client{Transport: roundTripper}, http.MethodPost, u)
	if !websocketsEnabled() {
		return spdyDialer, nil
	}
	wsDialer, err := portforward.NewSPDYOverWebsocketDialer(u, config)
	if err != nil {
		return nil, err
	}
	return portforward.NewFallbackDialer(wsDialer, spdyDialer, shouldFallBackToSPDY), nil
}
