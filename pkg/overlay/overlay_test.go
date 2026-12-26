package overlay

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/shipyard/shipyard-cli/pkg/requests"
)

func TestParseChoice(t *testing.T) {
	for text, want := range map[string]string{
		"redis=copy":          `{"name":"redis","choice":"copy"}`,
		"acme/api:redis=auto": `{"name":"redis","repo":"acme/api","choice":"auto"}`,
		"redis=default":       `{"name":"redis","choice":null}`,
		"redis":               "",
		"redis=":              "",
		"=copy":               "",
		":redis=copy":         "",
		"acme/api:=copy":      "",
		"redis=own":           "",
	} {
		choice, err := ParseChoice(text)
		if (err != nil) != (want == "") {
			t.Errorf("%s: err = %v", text, err)
		} else if got, _ := json.Marshal(choice); err == nil && string(got) != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}

func checkText(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestSettingsText(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{"available":true,"cluster_supported":true,"is_pr":true,"enabled":true,"share_data":true,
	  "separate_data":false,"force_full":false,"migration_paths":["db/migrate"],"forward_header":true,"schedulers":[{"repo":"a/b","name":"beat"}],
	  "services":[
	    {"repo":"a/b","name":"api","always_runs":null,"shared_until":"changed","inherited":"auto","header":{"forwards":false,"dropped_to":["cart"]}},
	    {"repo":"a/b","name":"beat","always_runs":null,"shared_until":"changed","inherited":"share"},
	    {"repo":"a/b","name":"db","store":"database","choice":"copy","always_runs":"setting","shared_until":"used","inherited":"auto"},
	    {"repo":"a/b","name":"seed","always_runs":null,"left_out":true,"shared_until":"changed","inherited":"auto"}]}`), &s); err != nil {
		t.Fatal(err)
	}
	checkText(t, s.String(),
		"apply to this pull request",
		"shared with the baseline",
		"(migration_paths): db/migrate",
		"WARNING: beat runs its schedule on shared data",
		"- api: shared until it changes; drops the baggage header in calls to cart\n",
		"- beat: shared until it changes; follows: share\n",
		"- db (database): runs even when unchanged (setting); choice: copy\n",
		"- seed: a job, left out",
	)
	s.SeparateData = true
	checkText(t, s.String(), "separate for this pull request")
	s.ShareData = false
	checkText(t, s.String(), "separate for every pull request")
	checkText(t, (&Settings{}).String(), "aren't available")
}

func TestPreviewText(t *testing.T) {
	var p Preview
	if err := json.Unmarshal([]byte(`{"full":null,"run":[{"repo":"a/b","name":"db","reason":"own_database"}],"shared":[{"repo":"a/c","name":"db"}],
	  "skipped_jobs":[{"repo":"a/b","name":"seed"}],"over_limit":{"size":5,"limit":4}}`), &p); err != nil {
		t.Fatal(err)
	}
	checkText(t, p.String(),
		"run 1 of 2 services:\n- a/b:db: own database\nFrom the baseline: a/c:db\n",
		"Jobs not run, as they could change shared data: a/b:seed",
		"the build would fail: it would run 5 services, and the application's limit is 4",
	)
	full, detail := "unowned_file", "shared.py"
	checkText(t, (&Preview{Full: &full, Detail: &detail}).String(), "every service (unowned file: shared.py)")
}

func TestRefusal(t *testing.T) {
	if text, ok := Refusal(requests.NewAPIError(400, []byte(`{"errors":[{"title":"a"},{"title":"b"}]}`))); !ok || text != "a; b" {
		t.Errorf("got %q, %v", text, ok)
	}
	for _, err := range []error{
		errors.New("no answer"),
		requests.NewAPIError(404, []byte(`{"errors":[{"title":"Environment not found"}]}`)),
		requests.NewAPIError(400, []byte(`<html>`)),
	} {
		if text, ok := Refusal(err); ok {
			t.Errorf("%v: got %q", err, text)
		}
	}
}
