package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/requests"
)

// NewHostedTool builds the tool a hosted server offers under name, using c for
// every API call. It returns nil for a tool HostedToolScopes doesn't list.
//
// Hosted tools never return a bypass_token. OpenAI's plugin guidelines say a
// tool response must not carry auth secrets, and the token gets past an
// environment's login gate. The hosted descriptions don't mention it either.
func NewHostedTool(c client.Client, name string) Tool {
	if _, ok := HostedToolScopes[name]; !ok {
		return nil
	}
	switch name {
	case "plan_application", "create_application", "update_application":
		return hostedTool{newHostedApplicationTool(c, name)}
	case "get_environments", "get_environment":
		return hostedTool{NewEnvironmentTool(c, name)}
	case "get_build_history", "get_failure_details", "get_build_logs", "get_overlay_traffic",
		"get_overlay_settings", "preview_overlay", "update_overlay", "get_overlay_baseline", "refresh_overlay_baseline",
		"get_overlay_suggestions", "decide_overlay_suggestion", "test_overlay_headers":
		return hostedTool{NewExtendedTool(c, name)}
	}
	return nil
}

// hostedDescriptions replace the local descriptions that tell the agent how to
// use a bypass_token, which a hosted tool never returns.
var hostedDescriptions = map[string]string{
	"get_environments": "List the Shipyard environments in the signed-in organization, with optional filtering: " +
		"each one's app, branch, state and preview URL.",
	"get_environment": "Get one environment by ID: its app, repos and branches, commit, state and preview URL. " +
		"A preview URL may ask whoever opens it to sign in first.",
}

// hostedTool is a tool as the hosted server offers it.
type hostedTool struct {
	Tool
}

func (t hostedTool) Definition() ToolDefinition {
	def := t.Tool.Definition()
	if desc, ok := hostedDescriptions[def.Name]; ok {
		def.Description = desc
	}
	return def
}

func (t hostedTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	out, err := t.Tool.Execute(ctx, params)
	return ScrubBypassTokens(out), err
}

// coreAnswer drops bypass tokens from core's answer to a hosted app tool before
// anything else reads it: the body, and the body of an API error. It has to run
// before env-value redaction, which masks env values inside JSON keys too: an
// env value of "bypass_token" (or 8 or more characters of it) renames the key,
// and hostedTool's scrub, which runs last and stays as a backstop, no longer
// finds it. The local server returns the token, so this is hosted only.
func (t *ApplicationTool) coreAnswer(body []byte, err error) ([]byte, error) {
	if !t.hosted {
		return body, err
	}
	if len(body) > 0 {
		body = []byte(ScrubBypassTokens(string(body)))
	}
	if apiErr, ok := requests.AsAPIError(err); ok {
		err = requests.NewAPIError(apiErr.StatusCode, []byte(ScrubBypassTokens(string(apiErr.Body))))
	}
	return body, err
}

// bypassTokenValue matches a bypass_token's value in any casing, also inside an
// escaped JSON string (a response body carried as a string field).
var bypassTokenValue = regexp.MustCompile(`(?i)(bypass_token\\*"\s*:\s*\\*")[^"\\]*`)

// ScrubBypassTokens drops every bypass_token field from a JSON result, and
// blanks any token value left in text: a result that isn't JSON, a body
// embedded as a string, or an error message (the hosted server runs its error
// text through this too, since an API error can carry the raw response body).
func ScrubBypassTokens(out string) string {
	if !strings.Contains(strings.ToLower(out), "bypass_token") {
		return out
	}
	dec := json.NewDecoder(strings.NewReader(out))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err == nil && !dec.More() && dropBypassTokens(v) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) == nil {
			out = string(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
		}
	}
	return bypassTokenValue.ReplaceAllString(out, "${1}")
}

// dropBypassTokens deletes bypass_token keys, in any casing, and reports
// whether it deleted one.
func dropBypassTokens(v any) bool {
	dropped := false
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if strings.EqualFold(k, "bypass_token") {
				delete(t, k)
				dropped = true
			} else if dropBypassTokens(child) {
				dropped = true
			}
		}
	case []any:
		for _, child := range t {
			if dropBypassTokens(child) {
				dropped = true
			}
		}
	}
	return dropped
}
