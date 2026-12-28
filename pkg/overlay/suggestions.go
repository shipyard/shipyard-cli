package overlay

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// Size is how many services a pull request that changes one service runs.
type Size struct {
	Total    int     `json:"total"`
	Smallest int     `json:"smallest"`
	Typical  int     `json:"typical"`
	Largest  int     `json:"largest"`
	Full     *string `json:"full"`
	Added    []struct {
		Reason   string    `json:"reason"`
		Services []service `json:"services"`
	} `json:"added"`
}

// Suggestions are what would make pull requests run fewer services. None applies until someone approves it.
type Suggestions struct {
	Stores struct {
		Supported   bool `json:"supported"`
		Days        int  `json:"days"`
		DaysNeeded  int  `json:"days_needed"`
		Suggestions []struct {
			Store           service   `json:"store"`
			OnlyAdd         []service `json:"only_add"`
			TypicalNow      int       `json:"typical_now"`
			TypicalThen     int       `json:"typical_then"`
			NeedsSharedData bool      `json:"needs_shared_data"`
		} `json:"suggestions"`
		Approved []struct {
			Store   service   `json:"store"`
			OnlyAdd []service `json:"only_add"`
			Ended   []service `json:"ended"`
		} `json:"approved"`
	} `json:"stores"`
	Folders struct {
		Suggestions []struct {
			Repo     string `json:"repo"`
			Folder   string `json:"folder"`
			PRs      int    `json:"prs"`
			Services []struct {
				Name string `json:"name"`
				// NotCopied says that the service's Dockerfile doesn't copy the folder
				NotCopied bool `json:"not_copied"`
			} `json:"services"`
		} `json:"suggestions"`
		Approved []struct {
			Repo     string   `json:"repo"`
			Folder   string   `json:"folder"`
			Services []string `json:"services"`
			Changed  []string `json:"changed"`
			Ended    []string `json:"ended"`
		} `json:"approved"`
	} `json:"folders"`
	MigrationPaths struct {
		Paths    []string `json:"paths"`
		Complete bool     `json:"complete"`
	} `json:"migration_paths"`
}

// Report is the size of pull requests, and what would make them smaller.
type Report struct {
	// Size is nil before the first build
	Size        *Size
	Suggestions Suggestions
}

// GetSuggestions returns the report, and the API's own answers as one.
func GetSuggestions(c client.Client, id string) (*Report, []byte, error) {
	var size struct {
		Data json.RawMessage `json:"data"`
	}
	if _, err := do(c, http.MethodGet, id, "overlay/size", nil, &size); err != nil {
		return nil, nil, err
	}
	var suggestions struct {
		Data json.RawMessage `json:"data"`
	}
	if _, err := do(c, http.MethodGet, id, "overlay/suggestions", nil, &suggestions); err != nil {
		return nil, nil, err
	}
	var report Report
	if err := json.Unmarshal(size.Data, &report.Size); err != nil {
		return nil, nil, fmt.Errorf(errUnexpected+": %w", err)
	}
	if err := json.Unmarshal(suggestions.Data, &report.Suggestions); err != nil {
		return nil, nil, fmt.Errorf(errUnexpected+": %w", err)
	}
	body, err := json.Marshal(map[string]any{
		"data": map[string]json.RawMessage{"size": size.Data, "suggestions": suggestions.Data},
	})
	return &report, body, err
}

// Decision is what someone says to a suggestion about a data store or a folder, for every pull request.
type Decision struct {
	// Action is approve, withdraw or dismiss. Only a folder's can be dismissed
	Action string
	Repo   string
	// One of these
	Store, Folder string
	// Services are those the suggestion names, or some of them, as name or owner/repo:name
	Services []string
}

func (d Decision) body() (map[string]any, error) {
	switch {
	case d.Repo == "":
		return nil, errors.New("name the repository, as owner/name")
	case (d.Store == "") == (d.Folder == ""):
		return nil, errors.New("name a store or a folder")
	case d.Action != "approve" && d.Action != "withdraw" && d.Action != "dismiss":
		return nil, errors.New("choose approve, withdraw or dismiss")
	case d.Action == "approve" && len(d.Services) == 0:
		return nil, errors.New("name the services that the suggestion is for")
	case d.Action != "approve" && len(d.Services) > 0:
		return nil, fmt.Errorf("%s applies to the whole suggestion: leave the services out", d.Action)
	case d.Store != "" && d.Action == "dismiss":
		return nil, errors.New("only a folder's suggestion can be dismissed")
	}
	services := make([]service, len(d.Services))
	for i, text := range d.Services {
		repo, name, hasRepo := strings.Cut(text, ":")
		if !hasRepo {
			repo, name = d.Repo, text
		}
		if repo == "" || name == "" {
			return nil, fmt.Errorf("%q: use service or owner/repo:service", text)
		}
		services[i] = service{Repo: repo, Name: name}
	}
	if d.Store != "" {
		body := map[string]any{"store": service{Repo: d.Repo, Name: d.Store}, "approve": d.Action == "approve"}
		if len(services) > 0 {
			body["only_add"] = services
		}
		return body, nil
	}
	body := map[string]any{"repo": d.Repo, "folder": d.Folder}
	if d.Action != "approve" {
		body[d.Action] = true
		return body, nil
	}
	names := make([]string, len(services))
	for i, s := range services {
		if s.Repo != d.Repo {
			return nil, fmt.Errorf("%s:%s: a folder only matters to services of its own repository", s.Repo, s.Name)
		}
		names[i] = s.Name
	}
	body["services"] = names
	return body, nil
}

// Validate says what is missing from it.
func (d Decision) Validate() error {
	_, err := d.body()
	return err
}

// Decide saves it for every pull request.
func Decide(c client.Client, id string, d Decision) error {
	body, err := d.body()
	if err != nil {
		return err
	}
	_, err = do(c, http.MethodPost, id, "overlay/suggestions", body, nil)
	return err
}

// String says what was saved.
func (d Decision) String() string {
	switch d.Action {
	case "approve":
		return "Approved. It applies to each pull request from its next build.\n"
	case "withdraw":
		return "Taken back, for each pull request from its next build.\n"
	default:
		return "Dismissed. Shipyard won't suggest it again.\n"
	}
}

// TestHeaders has the baseline sent a GET for each of paths, or for those of the settings without any.
func TestHeaders(c client.Client, id string, paths []string) ([]byte, error) {
	body := map[string]any{}
	if len(paths) > 0 {
		body["paths"] = paths
	}
	var answer struct{}
	return do(c, http.MethodPost, id, "overlay/header-test", body, &answer)
}

// String has the size first, and then what would make it smaller.
func (r *Report) String() string {
	var b strings.Builder
	if r.Size == nil {
		b.WriteString("The size of a pull request's environment isn't known before the first build.\n")
	} else {
		fmt.Fprintf(&b, "A pull request that changes one service runs %d to %d of %d services, typically %d.\n",
			r.Size.Smallest, r.Size.Largest, r.Size.Total, r.Size.Typical)
		if r.Size.Full != nil {
			fmt.Fprintf(&b, "Some run every service: %s.\n", words(*r.Size.Full))
		}
		var all []service
		for _, added := range r.Size.Added {
			all = append(all, added.Services...)
		}
		for _, added := range r.Size.Added {
			fmt.Fprintf(&b, "- added by %s: %s\n", words(added.Reason), labels(added.Services, several(all)))
		}
	}
	s := &r.Suggestions
	b.WriteString("\nSuggestions. None applies until someone approves it:\n")
	before := b.Len()
	for i := range s.Stores.Suggestions {
		of := &s.Stores.Suggestions[i]
		fmt.Fprintf(&b, "- store %s:%s: a changed service needs its own copy only with %s. A pull request would typically run %d services instead of %d",
			of.Store.Repo, of.Store.Name, labels(of.OnlyAdd, true), of.TypicalThen, of.TypicalNow)
		if of.NeedsSharedData {
			b.WriteString(", if pull requests share the baseline's data")
		}
		b.WriteString("\n")
	}
	for i := range s.Folders.Suggestions {
		of := &s.Folders.Suggestions[i]
		names := make([]string, len(of.Services))
		for j, svc := range of.Services {
			names[j] = svc.Name
			if svc.NotCopied {
				names[j] += " (its Dockerfile doesn't copy it)"
			}
		}
		fmt.Fprintf(&b, "- folder %s of %s: do these need it? %s. %d pull requests changed it\n", of.Folder, of.Repo, strings.Join(names, ", "), of.PRs)
	}
	if len(s.MigrationPaths.Paths) > 0 {
		fmt.Fprintf(&b, "- migration folders that the repositories seem to have (migration_paths of the settings): %s\n", strings.Join(s.MigrationPaths.Paths, ", "))
	}
	if b.Len() == before {
		b.WriteString("- none\n")
	}
	if !s.MigrationPaths.Complete {
		b.WriteString("Not every repository could be searched for migration folders.\n")
	}
	if s.Stores.Supported && s.Stores.Days < s.Stores.DaysNeeded {
		fmt.Fprintf(&b, "Shipyard has watched the data stores for %d of the %d days that it needs.\n", s.Stores.Days, s.Stores.DaysNeeded)
	}
	if len(s.Stores.Approved)+len(s.Folders.Approved) > 0 {
		b.WriteString("\nApproved:\n")
	}
	for i := range s.Stores.Approved {
		of := &s.Stores.Approved[i]
		fmt.Fprintf(&b, "- store %s:%s: %s", of.Store.Repo, of.Store.Name, orNone(labels(of.OnlyAdd, true)))
		if len(of.Ended) > 0 {
			fmt.Fprintf(&b, "; no longer for %s, which used it in another way since", labels(of.Ended, true))
		}
		b.WriteString("\n")
	}
	for i := range s.Folders.Approved {
		of := &s.Folders.Approved[i]
		fmt.Fprintf(&b, "- folder %s of %s: not needed by %s", of.Folder, of.Repo, orNone(strings.Join(of.Services, ", ")))
		if len(of.Changed) > 0 {
			fmt.Fprintf(&b, "; doesn't count for %s, which are built in another way since", strings.Join(of.Changed, ", "))
		}
		if len(of.Ended) > 0 {
			fmt.Fprintf(&b, "; ended for %s", strings.Join(of.Ended, ", "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func orNone(text string) string {
	if text == "" {
		return "no service"
	}
	return text
}
