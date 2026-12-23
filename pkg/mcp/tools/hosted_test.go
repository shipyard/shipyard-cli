package tools

import (
	"context"
	"encoding/json"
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

// A hosted description may not tell the agent to run the shipyard CLI: ChatGPT
// has no shell, and a hosted client may have no CLI. The local server keeps it.
func TestHostedDescriptionsDontNeedTheCLI(t *testing.T) {
	for name := range HostedToolScopes {
		if desc := NewHostedTool(client.Client{}, name).Definition().Description; strings.Contains(desc, "shipyard get") {
			t.Errorf("hosted %s's description tells the agent to run the shipyard CLI", name)
		}
	}
	if desc := NewEnvironmentTool(client.Client{}, "get_environment").Definition().Description; !strings.Contains(desc, getEnvironmentCLINote) {
		t.Error("local get_environment no longer explains how to fetch the token with the CLI")
	}
	if desc := NewHostedTool(client.Client{}, "get_environment").Definition().Description; !strings.Contains(desc, "shipyard_token") {
		t.Error("hosted get_environment lost its bypass_token guidance")
	}
}
