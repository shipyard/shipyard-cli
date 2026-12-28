package env

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

type overlayRequester struct {
	method, uri string
	body        any
}

func (r *overlayRequester) Do(method, uri, _ string, body any) ([]byte, error) {
	r.method, r.uri, r.body = method, uri, body
	return []byte(`{"data":{"started":"base"}}`), nil
}

func setOverlay(args ...string) (*overlayRequester, string, error) {
	r := &overlayRequester{}
	cmd := NewSetOverlayCmd(client.New(r, func() string { return "" }))
	cmd.SetArgs(append([]string{"12345"}, args...))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	sent, _ := json.Marshal(r.body)
	return r, string(sent), err
}

func TestSetOverlay(t *testing.T) {
	for args, want := range map[string]string{
		"--service redis=copy --service a/b:web=default --rebuild": `PATCH {"rebuild":true,"services":[{"name":"redis","choice":"copy"},{"name":"web","repo":"a/b","choice":null}]}`,
		"--off":                        `PATCH {"force_full":true}`,
		"--on":                         `PATCH {"force_full":false}`,
		"--off --all-prs":              `PATCH {"all_prs":true,"enabled":false}`,
		"--separate-data=false":        `PATCH {"separate_data":false}`,
		"--separate-data --preview":    `POST {"separate_data":true}`,
		"--all-prs --share-data":       `PATCH {"all_prs":true,"share_data":true}`,
		"--all-prs --migration-path a": `PATCH {"all_prs":true,"migration_paths":["a"]}`,
	} {
		r, sent, err := setOverlay(strings.Fields(args)...)
		if err != nil {
			t.Errorf("%s: %v", args, err)
		} else if got := r.method + " " + sent; got != want {
			t.Errorf("%s: sent %s, want %s", args, got, want)
		}
		if preview := strings.Contains(args, "--preview"); strings.HasSuffix(r.uri, "/environment/12345/overlay/preview") != preview {
			t.Errorf("%s: unexpected URL %s", args, r.uri)
		}
	}
}

func TestSetOverlayRefusesBeforeItAsks(t *testing.T) {
	for _, args := range []string{
		"", "--rebuild", "--share-data", "--migration-path a", "--service redis", "--on --off",
		"--off --preview --rebuild", "--all-prs --separate-data", "--all-prs --off --preview",
		"--off false", "--separate-data false --rebuild", "--service redis=copy web=copy",
	} {
		if r, _, err := setOverlay(strings.Fields(args)...); err == nil || r.method != "" {
			t.Errorf("%q: err = %v, sent %s", args, err, r.method)
		}
	}
}

func TestOverlayBaseline(t *testing.T) {
	r := &overlayRequester{}
	c := client.New(r, func() string { return "acme" })
	for _, tt := range []struct {
		cmd         *cobra.Command
		method, uri string
	}{
		{NewGetOverlayBaselineCmd(c), "GET", "/environment/12345/overlay/baseline?org=acme"},
		{newRebuildOverlayBaselineCmd(c), "POST", "/environment/12345/overlay/baseline/refresh?org=acme"},
	} {
		tt.cmd.SetArgs([]string{"12345"})
		if err := tt.cmd.Execute(); err != nil {
			t.Errorf("%s: %v", tt.uri, err)
		}
		if r.method != tt.method || !strings.HasSuffix(r.uri, tt.uri) || r.body != nil {
			t.Errorf("sent %s %s %v, want %s %s", r.method, r.uri, r.body, tt.method, tt.uri)
		}
	}
}

func TestOverlaySuggestionCommands(t *testing.T) {
	for args, want := range map[string]string{
		"set --folder a/b:docs --service api":     `/overlay/suggestions {"folder":"docs","repo":"a/b","services":["api"]}`,
		"set --folder a/b:docs --dismiss":         `/overlay/suggestions {"dismiss":true,"folder":"docs","repo":"a/b"}`,
		"set --store a/b:redis --withdraw":        `/overlay/suggestions {"approve":false,"store":{"repo":"a/b","name":"redis"}}`,
		"test":                                    `/overlay/header-test {}`,
		"test --path /a --path /b":                `/overlay/header-test {"paths":["/a","/b"]}`,
		"set":                                     "",
		"set --folder docs --dismiss":             "",
		"set --folder a/b:docs":                   "",
		"set --store a/b:r --folder a/b:f":        "",
		"set --folder a/b:f --dismiss --withdraw": "",
	} {
		r := &overlayRequester{}
		c := client.New(r, func() string { return "" })
		fields := strings.Fields(args)
		cmd := NewSetOverlaySuggestionCmd(c)
		if fields[0] == "test" {
			cmd = NewTestOverlayHeadersCmd(c)
		}
		cmd.SetArgs(append([]string{"12345"}, fields[1:]...))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		err := cmd.Execute()
		if want == "" {
			if err == nil || r.method != "" {
				t.Errorf("%s: err = %v, sent %s", args, err, r.method)
			}
			continue
		}
		sent, _ := json.Marshal(r.body)
		if got := r.uri + " " + string(sent); err != nil || r.method != "POST" || !strings.HasSuffix(got, "/environment/12345"+want) {
			t.Errorf("%s: err = %v, sent %s %s", args, err, r.method, got)
		}
	}
}
