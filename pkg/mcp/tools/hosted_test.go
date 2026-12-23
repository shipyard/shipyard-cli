package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// allToolNames lists every tool the local server can offer.
func allToolNames() map[string]bool {
	names := map[string]bool{"get_logs": true} // LogsTool has no definitions map
	for _, defs := range []map[string]ToolDefinition{
		toolDefinitions, extendedToolDefinitions, orgToolDefinitions,
		telepresenceToolDefinitions, serviceToolDefinitions, volumeToolDefinitions,
		applicationToolDefinitions,
	} {
		for name := range defs {
			names[name] = true
		}
	}
	return names
}

// OpenAI's plugin review rejected the hosted server because plan, create and
// update_application told the model to use put_env_vars, which the hosted
// server doesn't offer. A hosted description may name only hosted tools.
func TestHostedDescriptionsNameOnlyHostedTools(t *testing.T) {
	names := allToolNames()
	word := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
	for name := range HostedToolScopes {
		tool := NewHostedTool(client.Client{}, name)
		if tool == nil {
			t.Fatalf("NewHostedTool(%s) = nil", name)
		}
		def := tool.Definition()
		for _, ref := range word.FindAllString(def.Description, -1) {
			if !names[ref] {
				continue
			}
			if _, hosted := HostedToolScopes[ref]; !hosted {
				t.Errorf("hosted %s's description names %s, which the hosted server doesn't offer", name, ref)
			}
		}
	}
}

// The local server still points agents at put_env_vars, which it offers.
func TestLocalApplicationDescriptionsKeepPutEnvVars(t *testing.T) {
	for _, name := range []string{"plan_application", "create_application", "update_application"} {
		if desc := NewApplicationTool(client.Client{}, name).Definition().Description; !regexp.MustCompile(`\bput_env_vars\b`).MatchString(desc) {
			t.Errorf("local %s's description no longer names put_env_vars", name)
		}
	}
}

// update_application refuses env vars before any API call; the hosted copy's
// refusal must not send the agent to a tool it can't call either.
func TestUpdateApplicationEnvRefusalNamesOnlyOfferedTools(t *testing.T) {
	params := json.RawMessage(`{"application_id":"0b6c5a2e-3f1d-4c8e-9a7b-2d4e6f8a1c3b","env":[{"name":"A","value":"b"}]}`)
	for _, tc := range []struct {
		tool    Tool
		wantPut bool
	}{
		{NewHostedTool(client.Client{}, "update_application"), false},
		{NewApplicationTool(client.Client{}, "update_application"), true},
	} {
		_, err := tc.tool.Execute(context.Background(), params)
		if err == nil {
			t.Fatal("update_application accepted env")
		}
		if got := strings.Contains(err.Error(), "put_env_vars"); got != tc.wantPut {
			t.Errorf("error %q: names put_env_vars = %v, want %v", err, got, tc.wantPut)
		}
		if !strings.Contains(err.Error(), "Shipyard dashboard") {
			t.Errorf("error %q doesn't send the user to the Shipyard dashboard", err)
		}
	}
}

// Hosted descriptions don't mention the bypass token, which hosted tools never
// return, or a CLI the agent may not have.
func TestHostedDescriptionsOmitBypassToken(t *testing.T) {
	for name := range HostedToolScopes {
		desc := NewHostedTool(client.Client{}, name).Definition().Description
		for _, banned := range []string{"bypass", "shipyard_token", "shipyard get"} {
			if strings.Contains(desc, banned) {
				t.Errorf("hosted %s's description mentions %q", name, banned)
			}
		}
	}
	if desc := NewEnvironmentTool(client.Client{}, "get_environment").Definition().Description; !strings.Contains(desc, "bypass_token") {
		t.Error("local get_environment no longer explains the bypass_token it returns")
	}
}

type fixedTool struct{ out string }

func (f fixedTool) Definition() ToolDefinition { return ToolDefinition{Name: "get_environment"} }
func (f fixedTool) Execute(context.Context, json.RawMessage) (string, error) {
	return f.out, nil
}

// OpenAI's guidelines bar auth secrets from tool responses.
func TestHostedToolsDropBypassTokens(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"top level", `{"id":"e1","bypass_token":"s3cret","url":"https://a.example/?x=<1>"}`, `{"id":"e1","url":"https://a.example/?x=<1>"}`},
		{"nested in a list", `{"data":[{"bypass_token":"s3cret","n":1.50},{"bypass_token":null}]}`, `{"data":[{"n":1.50},{}]}`},
		{"in an envelope", `{"status":"created","data":{"app":{"name":"web","bypass_token":"s3cret"}}}`, `{"data":{"app":{"name":"web"}},"status":"created"}`},
		{"not JSON", `created app: {"bypass_token": "s3cret"}`, `created app: {"bypass_token": ""}`},
		{"no token", `{"b":1,"a":2}`, `{"b":1,"a":2}`},
		{"other casing", `{"Bypass_Token":"s3cret","n":1}`, `{"n":1}`},
		{"body embedded as a string", `{"detail":"{\"bypass_token\":\"s3cret\",\"x\":1}"}`, `{"detail":"{\"bypass_token\":\"\",\"x\":1}"}`},
	} {
		got, err := hostedTool{fixedTool{tc.in}}.Execute(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
		if strings.Contains(got, "s3cret") {
			t.Errorf("%s: token survived: %s", tc.name, got)
		}
	}
}

// An env value that redaction also masks inside JSON keys must not hide a
// bypass_token from the scrub: through the real create_application, for a
// created app, an already_exists answer and an error body. The local tool keeps
// the token, as it always has.
func TestHostedCreateApplicationDropsBypassTokenWhateverTheEnvValue(t *testing.T) {
	const token = "tok-9f8e7d6c5b4a39281706"
	app := `{"id":"u1","attributes":{"name":"app","bypass_token":"` + token + `"}}`
	answers := []struct {
		name   string
		status int
		body   string
	}{
		{"created", http.StatusCreated, `{"status":"created","data":` + app + `}`},
		{"already_exists", http.StatusOK, `{"status":"already_exists","data":` + app + `}`},
		{"error body", http.StatusBadRequest, `{"oops":true,"bypass_token":"` + token + `"}`},
	}
	for _, a := range answers {
		for _, value := range []string{"bypass_token", "bypass_t", "BYPASS_TOKEN", "an ordinary value"} {
			args, _ := json.Marshal(map[string]any{"repo": "o/r", "branch": "main", "head_sha": "abc",
				"services": []string{"web"}, "env": []map[string]any{{"name": "K", "value": value, "services": []string{}}}})

			c, _ := newAppServer(t, a.status, a.body)
			out, err := NewHostedTool(c, "create_application").Execute(context.Background(), args)
			if strings.Contains(out, token) || (err != nil && strings.Contains(err.Error(), token)) {
				t.Errorf("%s, env value %q: hosted create_application returned the bypass_token: out=%q err=%v",
					a.name, value, out, err)
			}

			if a.name == "created" && value == "an ordinary value" {
				c, _ = newAppServer(t, a.status, a.body)
				out, err = NewApplicationTool(c, "create_application").Execute(context.Background(), args)
				if err != nil || !strings.Contains(out, token) {
					t.Errorf("local create_application must still return the bypass_token: out=%q err=%v", out, err)
				}
			}
		}
	}
}
