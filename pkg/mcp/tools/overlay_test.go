package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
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
	  {"caller":{"repo":"a/b","name":"catalog"},"callee":{"repo":"a/b","name":"api"},"connections":false,"count":3,"lost":2,"maybe_lost":0,"last_at":"2026-12-24T10:00:00Z","measured":true},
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
