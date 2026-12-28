// Package overlay reads, previews and changes the overlay settings of an environment: which
// services a pull request runs itself, and which it uses from the shared baseline. The CLI and the
// MCP tools share it.
package overlay

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/requests"
	"github.com/shipyard/shipyard-cli/pkg/requests/uri"
)

// Choice is what is asked for one service.
type Choice struct {
	Name string `json:"name"`
	// Repo is owner/name. It's needed when several repositories have the service.
	Repo string `json:"repo,omitempty"`
	// Choice is auto, share or copy; nil takes the saved one back.
	Choice *string `json:"choice"`
}

// ParseChoice reads name=choice or owner/repo:name=choice. A choice of default takes the saved one
// back.
func ParseChoice(text string) (Choice, error) {
	service, choice, ok := strings.Cut(text, "=")
	repo, name, hasRepo := strings.Cut(service, ":")
	if !hasRepo {
		repo, name = "", service
	}
	if !ok || name == "" || choice == "" || (hasRepo && repo == "") {
		return Choice{}, fmt.Errorf("%q: use service=choice or owner/repo:service=choice", text)
	}
	result := Choice{Name: name, Repo: repo}
	switch choice {
	case "auto", "share", "copy":
		result.Choice = &choice
	case "default":
	default:
		return Choice{}, fmt.Errorf("%q: choose copy, share, auto or default", text)
	}
	return result, nil
}

type service struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
}

// Settings are the overlay settings that apply to an environment, and its services.
type Settings struct {
	Available        bool     `json:"available"`
	ClusterSupported bool     `json:"cluster_supported"`
	IsPR             bool     `json:"is_pr"`
	Enabled          bool     `json:"enabled"`
	ShareData        bool     `json:"share_data"`
	MigrationPaths   []string `json:"migration_paths"`
	MaxServices      int      `json:"max_services"`
	ForwardHeader    bool     `json:"forward_header"`
	HeaderTestPaths  []string `json:"header_test_paths"`
	// HeaderTest is nil before the first test
	HeaderTest *struct {
		TestedAt *string `json:"tested_at"`
		Requests []struct {
			Path   string `json:"path"`
			Status *int   `json:"status"`
		} `json:"requests"`
	} `json:"header_test"`
	// Of a pull request
	ForceFull    bool `json:"force_full"`
	SeparateData bool `json:"separate_data"`

	Services []struct {
		service
		Store       *string `json:"store"`
		Choice      *string `json:"choice"`
		Inherited   string  `json:"inherited"`
		AlwaysRuns  *string `json:"always_runs"`
		SharedUntil string  `json:"shared_until"`
		LeftOut     bool    `json:"left_out"`
		Header      *struct {
			Forwards  *bool    `json:"forwards"`
			DroppedTo []string `json:"dropped_to"`
			// EncryptedTo are services it calls over TLS, where the header can't be read
			EncryptedTo []string `json:"encrypted_to"`
		} `json:"header"`
		// Lock says whether the baseline's database refuses schema changes. nil before a pull request used it
		Lock *string `json:"lock"`
	} `json:"services"`
	Schedulers []service `json:"schedulers"`
}

// Preview is what a pull request's next build would run.
type Preview struct {
	Full   *string `json:"full"`
	Detail *string `json:"detail"`
	Run    []struct {
		service
		Reason string `json:"reason"`
	} `json:"run"`
	Shared      []service `json:"shared"`
	SkippedInit []service `json:"skipped_init"`
	SkippedJobs []service `json:"skipped_jobs"`
	Schedulers  []service `json:"schedulers"`
	OverLimit   *struct {
		Size  int `json:"size"`
		Limit int `json:"limit"`
	} `json:"over_limit"`
}

// Update is the answer to a change.
type Update struct {
	Settings        Settings `json:"data"`
	RebuildQueued   bool     `json:"rebuild_queued"`
	BuildInProgress bool     `json:"build_in_progress"`
}

// Get returns the settings, and the API's own answer.
func Get(c client.Client, id string) (*Settings, []byte, error) {
	var answer struct {
		Data Settings `json:"data"`
	}
	body, err := do(c, http.MethodGet, id, "overlay", nil, &answer)
	return &answer.Data, body, err
}

// GetPreview returns what the pull request's next build would run with changes, which aren't saved.
func GetPreview(c client.Client, id string, changes map[string]any) (*Preview, []byte, error) {
	var answer struct {
		Data Preview `json:"data"`
	}
	body, err := do(c, http.MethodPost, id, "overlay/preview", changes, &answer)
	return &answer.Data, body, err
}

// Set saves changes: only what they name.
func Set(c client.Client, id string, changes map[string]any) (*Update, []byte, error) {
	var answer Update
	body, err := do(c, http.MethodPatch, id, "overlay", changes, &answer)
	if err != nil && mayBeDone(err) {
		err = &UnknownOutcomeError{Cause: err}
	}
	return &answer, body, err
}

// UnknownOutcomeError is for a change that was sent, without an answer that says what became of it.
type UnknownOutcomeError struct{ Cause error }

func (e *UnknownOutcomeError) Error() string {
	return fmt.Sprintf("no usable answer from Shipyard (%v): the change may be saved, and a rebuild queued if you asked for one. "+
		"Check the overlay settings and the environment's builds before you try again", e.Cause)
}

func (e *UnknownOutcomeError) Unwrap() error { return e.Cause }

// mayBeDone says whether a failed change can have been made: the API works on after the client gives up, and queues
// the rebuild before it answers.
func mayBeDone(err error) bool {
	if apiErr, ok := requests.AsAPIError(err); ok {
		return apiErr.StatusCode >= http.StatusInternalServerError
	}
	for _, text := range []string{"took too long to respond", "error sending API request", "error reading response body", errUnexpected} {
		if strings.Contains(err.Error(), text) {
			return true
		}
	}
	return false
}

const errUnexpected = "unexpected response from the overlay API"

func do(c client.Client, method, id, resource string, payload map[string]any, answer any) ([]byte, error) {
	params := map[string]string{}
	if c.OrgLookupFn != nil {
		if org := c.OrgLookupFn(); org != "" {
			params["org"] = org
		}
	}
	var sent any
	if payload != nil {
		sent = payload
	}
	body, err := c.Requester.Do(method, uri.CreateResourceURI("", "environment", id, resource, params), "application/json", sent)
	if err != nil {
		return nil, err
	}
	if answer == nil {
		return body, nil
	}
	if err := json.Unmarshal(body, answer); err != nil {
		return nil, fmt.Errorf(errUnexpected+": %w", err)
	}
	return body, nil
}

// Refusal is what the API says is wrong with the request, when err is that.
func Refusal(err error) (string, bool) {
	apiErr, ok := requests.AsAPIError(err)
	if !ok || (apiErr.StatusCode != http.StatusBadRequest && apiErr.StatusCode != http.StatusConflict) {
		return "", false
	}
	var body struct {
		Errors []struct {
			Title string `json:"title"`
		} `json:"errors"`
	}
	if json.Unmarshal(apiErr.Body, &body) != nil {
		return "", false
	}
	var titles []string
	for _, e := range body.Errors {
		if e.Title != "" {
			titles = append(titles, e.Title)
		}
	}
	return strings.Join(titles, "; "), len(titles) > 0
}

// PRSettings and AllPRsSettings are the settings of one pull request, and of a base environment.
var (
	PRSettings     = []string{"force_full", "separate_data", "services"}
	AllPRsSettings = []string{
		"enabled", "share_data", "migration_paths", "max_services", "forward_header", "header_test_paths", "services",
	}
)

// ErrNothingToChange is for a request without a setting.
var ErrNothingToChange = errors.New("name at least one setting to change")

func label(s service, severalRepos bool) string {
	if severalRepos {
		return s.Repo + ":" + s.Name
	}
	return s.Name
}

func labels(services []service, severalRepos bool) string {
	names := make([]string, len(services))
	for i, s := range services {
		names[i] = label(s, severalRepos)
	}
	return strings.Join(names, ", ")
}

func several(services []service) bool {
	for _, s := range services {
		if s.Repo != services[0].Repo {
			return true
		}
	}
	return false
}

// words turns one of the API's codes, such as own_database, into text.
func words(code string) string { return strings.ReplaceAll(code, "_", " ") }

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// String describes the settings, with a line for each service.
func (s *Settings) String() string {
	if !s.Available {
		return "Overlay environments aren't available for this environment.\n"
	}
	var b strings.Builder
	who := "every pull request of this environment"
	if s.IsPR {
		who = "this pull request"
	}
	fmt.Fprintf(&b, "Overlay settings that apply to %s. Changes apply from the next build.\n", who)
	fmt.Fprintf(&b, "- Overlay environments (enabled): %s\n", onOff(s.Enabled))
	if s.IsPR {
		fmt.Fprintf(&b, "- Run every service for this pull request (force_full): %s\n", onOff(s.ForceFull))
	}
	separate := !s.ShareData || s.SeparateData
	switch {
	case !separate:
		b.WriteString("- Databases and caches: shared with the baseline (share_data on). Pull requests can change each other's data\n")
	case s.ShareData:
		b.WriteString("- Databases, caches and queues: separate for this pull request (separate_data on)\n")
	default:
		b.WriteString("- Databases, caches and queues: separate for every pull request (share_data off)\n")
	}
	paths := "not set, so no database is shared"
	if len(s.MigrationPaths) > 0 {
		paths = strings.Join(s.MigrationPaths, ", ")
	}
	fmt.Fprintf(&b, "- Migration folders (migration_paths): %s\n", paths)
	if s.MaxServices > 0 {
		fmt.Fprintf(&b, "- Most services a pull request may run (max_services): %d\n", s.MaxServices)
	}
	fmt.Fprintf(&b, "- Pass the baggage header on automatically (forward_header): %s\n", onOff(s.ForwardHeader))
	if len(s.HeaderTestPaths) > 0 {
		fmt.Fprintf(&b, "- Test requests (header_test_paths): %s\n", strings.Join(s.HeaderTestPaths, ", "))
	}
	if s.HeaderTest != nil && s.HeaderTest.TestedAt != nil && len(s.HeaderTest.Requests) > 0 {
		results := make([]string, len(s.HeaderTest.Requests))
		for i, r := range s.HeaderTest.Requests {
			results[i] = r.Path + " no answer"
			if r.Status != nil {
				results[i] = fmt.Sprintf("%s %d", r.Path, *r.Status)
			}
		}
		fmt.Fprintf(&b, "- Tested at %s: %s\n", *s.HeaderTest.TestedAt, strings.Join(results, ", "))
	}
	if !s.ClusterSupported {
		b.WriteString("WARNING: the cluster needs an update first. Until then every pull request runs every service.\n")
	}

	keys := make([]service, len(s.Services))
	for i := range s.Services {
		keys[i] = s.Services[i].service
	}
	severalRepos := several(keys)
	if len(s.Schedulers) > 0 {
		fmt.Fprintf(&b, "WARNING: %s runs its schedule on shared data in each pull request that runs it, besides the baseline's own.\n",
			labels(s.Schedulers, severalRepos))
	}
	b.WriteString("\nServices")
	if len(s.Services) == 0 {
		b.WriteString(": not known before the first build\n")
		return b.String()
	}
	b.WriteString(":\n")
	for i := range s.Services {
		svc := &s.Services[i]
		fmt.Fprintf(&b, "- %s", label(svc.service, severalRepos))
		if svc.Store != nil {
			fmt.Fprintf(&b, " (%s)", *svc.Store)
		}
		switch {
		case svc.LeftOut:
			b.WriteString(": a job, left out while data is shared")
		case svc.AlwaysRuns != nil:
			fmt.Fprintf(&b, ": runs even when unchanged (%s)", words(*svc.AlwaysRuns))
		case svc.SharedUntil == "used":
			b.WriteString(": runs with a service that uses it, otherwise shared")
		case svc.SharedUntil == "migration":
			b.WriteString(": shared until a migration changes")
		default:
			b.WriteString(": shared until it changes")
		}
		if svc.Choice != nil {
			fmt.Fprintf(&b, "; choice: %s", *svc.Choice)
		} else if svc.Inherited != "auto" {
			fmt.Fprintf(&b, "; follows: %s", svc.Inherited)
		}
		if h := svc.Header; h != nil && h.Forwards != nil && !*h.Forwards {
			fmt.Fprintf(&b, "; drops the baggage header in calls to %s", strings.Join(h.DroppedTo, ", "))
		}
		if h := svc.Header; h != nil && len(h.EncryptedTo) > 0 {
			fmt.Fprintf(&b, "; calls %s over TLS, where the baggage header can't be read", strings.Join(h.EncryptedTo, ", "))
		}
		if svc.Lock != nil && *svc.Lock != "locked" {
			fmt.Fprintf(&b, "; doesn't refuse schema changes (%s)", words(*svc.Lock))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// String describes the preview.
func (p *Preview) String() string {
	var b strings.Builder
	if p.Full != nil {
		fmt.Fprintf(&b, "The next build would run every service (%s", words(*p.Full))
		if p.Detail != nil && *p.Detail != "" {
			fmt.Fprintf(&b, ": %s", *p.Detail)
		}
		b.WriteString(").\n")
	} else {
		var keys []service
		for i := range p.Run {
			keys = append(keys, p.Run[i].service)
		}
		keys = append(append(keys, p.Shared...), p.SkippedJobs...)
		severalRepos := several(keys)
		fmt.Fprintf(&b, "The next build would run %d of %d services:\n", len(p.Run), len(p.Run)+len(p.Shared))
		for i := range p.Run {
			fmt.Fprintf(&b, "- %s: %s\n", label(p.Run[i].service, severalRepos), words(p.Run[i].Reason))
		}
		if len(p.Shared) > 0 {
			fmt.Fprintf(&b, "From the baseline: %s\n", labels(p.Shared, severalRepos))
		}
		if len(p.SkippedInit) > 0 {
			fmt.Fprintf(&b, "Init commands not run, as they could change shared data: %s\n", labels(p.SkippedInit, severalRepos))
		}
		if len(p.SkippedJobs) > 0 {
			fmt.Fprintf(&b, "Jobs not run, as they could change shared data: %s\n", labels(p.SkippedJobs, severalRepos))
		}
		if len(p.Schedulers) > 0 {
			fmt.Fprintf(&b, "WARNING: %s would also run its schedule on shared data, besides the baseline's own.\n", labels(p.Schedulers, severalRepos))
		}
	}
	if p.OverLimit != nil {
		fmt.Fprintf(&b, "WARNING: the build would fail: it would run %d services, and the application's limit is %d.\n", p.OverLimit.Size, p.OverLimit.Limit)
	}
	return b.String()
}

// String says what was saved and whether it is being built.
func (u *Update) String() string {
	state := "Saved. "
	switch {
	case u.RebuildQueued:
		state += "A rebuild of this pull request is queued."
	case u.Settings.IsPR:
		state += "It applies from this pull request's next build. None was started."
	default:
		state += "It applies to each pull request from its next build. None was started."
	}
	return state + "\n\n" + u.Settings.String()
}
