package tools

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/mcp/errors"
	"github.com/shipyard/shipyard-cli/pkg/mcp/validation"
	"github.com/shipyard/shipyard-cli/pkg/overlay"
	"github.com/shipyard/shipyard-cli/pkg/requests/uri"
)

type overlayService struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
}

type overlayPath struct {
	// Caller is nil when it isn't known
	Caller *overlayService `json:"caller"`
	Callee overlayService  `json:"callee"`
	// Connections says that Count is connections, of a protocol that isn't HTTP
	Connections bool `json:"connections"`
	Count       int  `json:"count"`
	// Lost is how many of Count came without the environment's header
	Lost int `json:"lost"`
	// MaybeLost counts requests without the header that may have been another environment's
	MaybeLost int     `json:"maybe_lost"`
	LastAt    *string `json:"last_at"`
	// Measured is false between two services the environment runs itself
	Measured bool `json:"measured"`
	// CallerShared says that Caller is the baseline's, not the environment's own. nil from an older API
	CallerShared *bool `json:"caller_shared"`
	// Encrypted says that connections used TLS, where the header can't be read
	Encrypted bool `json:"encrypted"`
}

type overlayTraffic struct {
	Status     string           `json:"status"`
	Since      *string          `json:"since"`
	Paths      []overlayPath    `json:"paths"`
	NotReached []overlayService `json:"not_reached"`
}

// executeOverlay runs the tools that read, preview and change the overlay settings.
func (t *ExtendedTool) executeOverlay(params json.RawMessage) (string, error) {
	var id struct {
		EnvironmentID string `json:"environment_id"`
		Services      []struct {
			Name   string `json:"name"`
			Repo   string `json:"repo"`
			Choice string `json:"choice"`
		} `json:"services"`
	}
	changes := map[string]any{}
	if err := json.Unmarshal(params, &id); err != nil {
		return "", errors.ValidationError(t.name, "parameters", err.Error())
	}
	if err := json.Unmarshal(params, &changes); err != nil {
		return "", errors.ValidationError(t.name, "parameters", err.Error())
	}
	if err := validation.ValidateEnvironmentID(id.EnvironmentID); err != nil {
		return "", errors.ValidationError(t.name, "environment_id", err.Error())
	}
	switch t.name {
	case "get_overlay_baseline":
		status, _, err := overlay.GetBaseline(t.client, id.EnvironmentID)
		if err != nil {
			return "", t.overlayError(err, id.EnvironmentID)
		}
		return status.String(), nil
	case "refresh_overlay_baseline":
		result, _, err := overlay.RefreshBaseline(t.client, id.EnvironmentID)
		if err != nil {
			return "", t.overlayError(err, id.EnvironmentID)
		}
		return result.String(), nil
	}
	delete(changes, "environment_id")
	if t.name == "get_overlay_settings" {
		settings, _, err := overlay.Get(t.client, id.EnvironmentID)
		if err != nil {
			return "", t.overlayError(err, id.EnvironmentID)
		}
		return settings.String(), nil
	}

	choices := make([]overlay.Choice, len(id.Services))
	for i, s := range id.Services {
		choices[i] = overlay.Choice{Name: s.Name, Repo: s.Repo}
		if s.Choice == "" {
			return "", errors.ValidationError(t.name, "services", fmt.Sprintf("services[%d] requires a choice", i))
		}
		if s.Choice != "default" {
			choices[i].Choice = &id.Services[i].Choice
		}
	}
	delete(changes, "services")
	if len(choices) > 0 {
		changes["services"] = choices
	}
	if t.name == "preview_overlay" {
		preview, _, err := overlay.GetPreview(t.client, id.EnvironmentID, changes)
		if err != nil {
			return "", t.overlayError(err, id.EnvironmentID)
		}
		return preview.String(), nil
	}
	update, _, err := overlay.Set(t.client, id.EnvironmentID, changes)
	if err != nil {
		return "", t.overlayError(err, id.EnvironmentID)
	}
	return update.String(), nil
}

// executeOverlaySuggestions runs the tools about what would make pull requests smaller.
func (t *ExtendedTool) executeOverlaySuggestions(params json.RawMessage) (string, error) {
	var p struct {
		EnvironmentID string   `json:"environment_id"`
		Decision      string   `json:"decision"`
		Repo          string   `json:"repo"`
		Store         string   `json:"store"`
		Folder        string   `json:"folder"`
		Services      []string `json:"services"`
		Paths         []string `json:"paths"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", errors.ValidationError(t.name, "parameters", err.Error())
	}
	if err := validation.ValidateEnvironmentID(p.EnvironmentID); err != nil {
		return "", errors.ValidationError(t.name, "environment_id", err.Error())
	}
	switch t.name {
	case "get_overlay_suggestions":
		report, _, err := overlay.GetSuggestions(t.client, p.EnvironmentID)
		if err != nil {
			return "", t.overlayError(err, p.EnvironmentID)
		}
		return report.String(), nil
	case "test_overlay_headers":
		if _, err := overlay.TestHeaders(t.client, p.EnvironmentID, p.Paths); err != nil {
			return "", t.overlayError(err, p.EnvironmentID)
		}
		return "Sent. get_overlay_settings has the results within a minute.\n", nil
	}
	decision := overlay.Decision{Action: p.Decision, Repo: p.Repo, Store: p.Store, Folder: p.Folder, Services: p.Services}
	if err := decision.Validate(); err != nil {
		return "", errors.ValidationError(t.name, "decision", err.Error())
	}
	if err := overlay.Decide(t.client, p.EnvironmentID, decision); err != nil {
		return "", t.overlayError(err, p.EnvironmentID)
	}
	return decision.String(), nil
}

func (t *ExtendedTool) overlayError(err error, id string) error {
	if text, ok := overlay.Refusal(err); ok {
		return errors.NewMCPError(t.name, text, err)
	}
	// Its own words: the advice for a slow answer is to retry, and that could rebuild twice
	var unknown *overlay.UnknownOutcomeError
	if stderrors.As(err, &unknown) {
		return errors.NewMCPError(t.name, unknown.Error(), err).
			WithSuggestion("Call get_overlay_settings, and get_build_history to see whether a rebuild started")
	}
	return errors.ParseHTTPError(t.name, err, id)
}

func (t *ExtendedTool) executeGetOverlayTraffic(params json.RawMessage) (string, error) {
	const name = "get_overlay_traffic"
	var toolParams struct {
		EnvironmentID string `json:"environment_id"`
	}
	if err := json.Unmarshal(params, &toolParams); err != nil {
		return "", errors.ValidationError(name, "parameters", err.Error())
	}
	if err := validation.ValidateEnvironmentID(toolParams.EnvironmentID); err != nil {
		return "", errors.ValidationError(name, "environment_id", err.Error())
	}
	body, err := t.getWithRetry(uri.CreateResourceURI("", "environment", toolParams.EnvironmentID, "overlay-traffic", t.orgParams()))
	if err != nil {
		return "", errors.ParseHTTPError(name, err, toolParams.EnvironmentID)
	}
	var resp struct {
		Data *overlayTraffic `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("unexpected response from the overlay traffic API: %w", err)
	}
	return formatOverlayTraffic(resp.Data), nil
}

func formatOverlayTraffic(traffic *overlayTraffic) string {
	if traffic == nil {
		return "This environment shares no services with a baseline, or it isn't running: every request it gets is answered by its own services.\n"
	}
	switch traffic.Status {
	case "ok":
	case "not_running":
		return "Nothing to report: the environment's current build isn't running.\n"
	case "not_measured":
		return "Requests aren't counted for this environment: its baseline was deployed by an older version of Shipyard. " +
			"This doesn't show whether requests reached the changed services.\n"
	default:
		return "The cluster didn't answer. This doesn't show whether requests reached the changed services. Try again in 10 seconds or more.\n"
	}

	var b strings.Builder
	for _, p := range traffic.Paths {
		if p.Lost == 0 {
			continue
		}
		fmt.Fprintf(&b, "WARNING: %s doesn't pass on the `baggage` header. %s from it to %s arrived without the header, so from there on the baseline's services answered, "+
			"even where this environment runs its own. Make %s pass the header on", overlayCaller(p), overlayCount(p.Lost, p.Connections), p.Callee.Name, overlayCaller(p))
		if p.Caller != nil && p.CallerShared != nil {
			// Between services the environment runs itself, no request needs the header
			own := *p.Caller
			if !*p.CallerShared {
				own = p.Callee
			}
			fmt.Fprintf(&b, ", or have this environment run its own %s: call preview_overlay, then update_overlay, with "+
				`services [{"name": %q, "repo": %q, "choice": "copy"}]`, own.Name, own.Name, own.Repo)
		}
		b.WriteString(".\n")
	}
	if len(traffic.NotReached) > 0 {
		names := make([]string, len(traffic.NotReached))
		for i, s := range traffic.NotReached {
			names[i] = s.Name
		}
		fmt.Fprintf(&b, "WARNING: changed, but no request of this environment reached it since this build was deployed: %s. "+
			"Don't report these changes as verified.\n", strings.Join(names, ", "))
	}
	if b.Len() == 0 {
		b.WriteString("No request is known to have missed this environment's code.\n")
	}

	b.WriteString("\nCalls between services")
	if traffic.Since != nil {
		fmt.Fprintf(&b, ", counted since %s", *traffic.Since)
	}
	b.WriteString(":\n")
	if len(traffic.Paths) == 0 {
		b.WriteString("- none seen yet\n")
	}
	for _, p := range traffic.Paths {
		fmt.Fprintf(&b, "- %s -> %s: %s\n", overlayCaller(p), p.Callee.Name, overlayPathText(p))
	}
	b.WriteString("\nA request can take 30 seconds to be counted. Requests to the environment's URL, and calls between two " +
		"services it runs itself, aren't counted.\n")
	return b.String()
}

func overlayCaller(p overlayPath) string {
	if p.Caller == nil {
		return "an unknown caller"
	}
	return p.Caller.Name
}

func overlayCount(n int, connections bool) string {
	noun := "request"
	if connections {
		noun = "connection"
	}
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func overlayPathText(p overlayPath) string {
	var parts []string
	if p.Count > 0 {
		text := overlayCount(p.Count, p.Connections)
		if p.LastAt != nil {
			text += ", last at " + *p.LastAt
		}
		parts = append(parts, text)
	}
	if p.Lost > 0 {
		parts = append(parts, fmt.Sprintf("%d without the header", p.Lost))
	}
	if p.Encrypted {
		parts = append(parts, "over TLS, where the header can't be read: the baseline's "+p.Callee.Name+" answers")
	}
	if p.MaybeLost > 0 {
		parts = append(parts, fmt.Sprintf("%d without the header that may have been another environment's", p.MaybeLost))
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, "; ")
	case !p.Measured:
		return "not measured (this environment runs both)"
	default:
		return "none from this environment yet"
	}
}
