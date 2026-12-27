package overlay

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

func TestBaselineText(t *testing.T) {
	var s BaselineStatus
	if err := json.Unmarshal([]byte(`{"updating":"base","newer_available":true,"baselines":[
	  {"state":"running","serving":true,"commits":[{"repo":"a/b","branch":"main","short_hash":"cc03e74","behind":0,"dropped":true}],"prs":[]},
	  {"state":"running","used":true,"commits":[
	    {"repo":"a/b","branch":"main","short_hash":"91ab2f0","behind":3},{"repo":"a/c","branch":"main","short_hash":"4be1d20","behind":null},
	    {"repo":"a/d","branch":"main","short_hash":"5","behind":1},{"repo":"a/e","branch":"main","short_hash":"6","behind":100},
	    {"repo":"a/f","branch":null,"short_hash":"7","behind":0}],
	   "prs":[{"uuid":"env-9","repo":"a/b","number":9}]},
	  {"state":"running","commits":[{"repo":"a/b","branch":"main","short_hash":"1","behind":null}],"prs":[]}]}`), &s); err != nil {
		t.Fatal(err)
	}
	checkText(t, s.String(),
		"Baseline (running), used by new pull request builds\n- a/b at cc03e74: has commits that main no longer has\n- Pull requests that use it: none\n",
		"Baseline (running), used here\n- a/b at 91ab2f0: 3 commits behind main\n- a/c at 4be1d20: couldn't be compared with main\n",
		"- a/d at 5: 1 commit behind main\n- a/e at 6: 100 or more commits behind main\n- a/f at 7: up to date with its branch\n",
		"use it: a/b#9 (env-9)\n",
		"kept for the pull requests that use it\n- a/b at 1\n",
		"The base environment is being built",
		"uses an older baseline",
	)
	checkText(t, (&BaselineStatus{}).String(), "no baseline yet")
	checkText(t, (*BaselineStatus)(nil).String(), "aren't on")
}

func TestRefreshedText(t *testing.T) {
	for started, want := range map[string]string{
		"base": "base environment is being built", "baseline": "is being made", "up_to_date": "already has",
		"pr": "being rebuilt at the commit it has", "something_new": "something new",
	} {
		checkText(t, (&Refreshed{Started: started}).String(), want)
	}
}

type fakeRequester string

func (f fakeRequester) Do(string, string, string, any) ([]byte, error) { return []byte(f), nil }

func TestRefreshWithoutAnAnswerIsNotASuccess(t *testing.T) {
	for _, body := range []string{`{}`, `{"data":null}`, `{"data":{}}`} {
		_, _, err := RefreshBaseline(client.New(fakeRequester(body), nil), "id")
		var unknown *UnknownOutcomeError
		if !errors.As(err, &unknown) {
			t.Errorf("%s: got %v", body, err)
		}
	}
	got, _, err := RefreshBaseline(client.New(fakeRequester(`{"data":{"started":"pr"}}`), nil), "id")
	if err != nil || got.Started != "pr" {
		t.Errorf("got %v, %v", got, err)
	}
}
