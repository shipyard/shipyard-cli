package overlay

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// maxBehind is as far as the API counts.
const maxBehind = 100

// Baseline is one of the shared environments that answer for the services pull requests don't run.
type Baseline struct {
	State   string `json:"state"`
	Serving bool   `json:"serving"`
	Used    bool   `json:"used"`
	Commits []struct {
		Repo      string  `json:"repo"`
		Branch    *string `json:"branch"`
		ShortHash string  `json:"short_hash"`
		Behind    *int    `json:"behind"`
		Dropped   bool    `json:"dropped"`
	} `json:"commits"`
	PRs []struct {
		UUID   string `json:"uuid"`
		Repo   string `json:"repo"`
		Number int    `json:"number"`
	} `json:"prs"`
}

// BaselineStatus is what the baselines of an environment run, and who uses them.
type BaselineStatus struct {
	Baselines      []Baseline `json:"baselines"`
	Updating       *string    `json:"updating"`
	NewerAvailable bool       `json:"newer_available"`
	CanRefresh     bool       `json:"can_refresh"`
}

// Refreshed is what a refresh started.
type Refreshed struct {
	Started   string  `json:"started"`
	BuildUUID *string `json:"build_uuid"`
}

// GetBaseline returns nil without overlay environments.
func GetBaseline(c client.Client, id string) (*BaselineStatus, []byte, error) {
	var answer struct {
		Data *BaselineStatus `json:"data"`
	}
	body, err := do(c, http.MethodGet, id, "overlay/baseline", nil, &answer)
	return answer.Data, body, err
}

// RefreshBaseline has a baseline made of the base environment's newest commits, or rebuilds a pull request to use the
// newest one.
func RefreshBaseline(c client.Client, id string) (*Refreshed, []byte, error) {
	var answer struct {
		Data Refreshed `json:"data"`
	}
	body, err := do(c, http.MethodPost, id, "overlay/baseline/refresh", nil, &answer)
	if err == nil && answer.Data.Started == "" {
		err = errors.New(errUnexpected)
	}
	if err != nil && mayBeDone(err) {
		err = &UnknownOutcomeError{Cause: err}
	}
	return &answer.Data, body, err
}

// String has a paragraph for each baseline, newest first.
func (s *BaselineStatus) String() string {
	if s == nil {
		return "This environment has no baseline: overlay environments aren't on for it.\n"
	}
	var b strings.Builder
	if len(s.Baselines) == 0 {
		b.WriteString("There is no baseline yet. It's made once the base environment has run.\n")
	}
	for i := range s.Baselines {
		baseline := &s.Baselines[i]
		fmt.Fprintf(&b, "Baseline (%s)%s\n", baseline.State, baseline.role())
		for _, c := range baseline.Commits {
			fmt.Fprintf(&b, "- %s at %s", c.Repo, c.ShortHash)
			branch := "its branch"
			if c.Branch != nil {
				branch = *c.Branch
			}
			switch {
			case c.Dropped:
				fmt.Fprintf(&b, ": has commits that %s no longer has", branch)
			case c.Behind == nil:
				if baseline.Used || baseline.Serving {
					fmt.Fprintf(&b, ": couldn't be compared with %s", branch)
				}
			case *c.Behind == 0:
				fmt.Fprintf(&b, ": up to date with %s", branch)
			case *c.Behind == 1:
				fmt.Fprintf(&b, ": 1 commit behind %s", branch)
			case *c.Behind >= maxBehind:
				fmt.Fprintf(&b, ": %d or more commits behind %s", maxBehind, branch)
			default:
				fmt.Fprintf(&b, ": %d commits behind %s", *c.Behind, branch)
			}
			b.WriteString("\n")
		}
		prs := make([]string, len(baseline.PRs))
		for j, pr := range baseline.PRs {
			prs[j] = fmt.Sprintf("%s#%d (%s)", pr.Repo, pr.Number, pr.UUID)
		}
		if len(prs) == 0 {
			prs = []string{"none"}
		}
		fmt.Fprintf(&b, "- Pull requests that use it: %s\n", strings.Join(prs, ", "))
	}
	if s.Updating != nil {
		switch *s.Updating {
		case "base":
			b.WriteString("The base environment is being built. A new baseline is made once it runs.\n")
		case "baseline":
			b.WriteString("A new baseline is being made.\n")
		}
	}
	if s.NewerAvailable {
		b.WriteString("This pull request uses an older baseline. Its next build uses the newest.\n")
	}
	return b.String()
}

func (b *Baseline) role() string {
	switch {
	case b.Used && b.Serving:
		return ", used here and by new pull request builds"
	case b.Used:
		return ", used here"
	case b.Serving:
		return ", used by new pull request builds"
	case b.State == "running":
		return ", kept for the pull requests that use it"
	default:
		return ""
	}
}

func (r *Refreshed) String() string {
	switch r.Started {
	case "base":
		return "The base environment is being built with its newest commits. A new baseline is made once it runs.\n"
	case "baseline":
		return "A new baseline is being made. Pull requests use it from their next build once it runs.\n"
	case "up_to_date":
		return "The baseline already has the newest commits and settings.\n"
	case "pr":
		return "This pull request is being rebuilt at the commit it has, to use the newest baseline.\n"
	default:
		return "Started: " + words(r.Started) + ".\n"
	}
}
