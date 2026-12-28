package overlay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

type answers map[string]string

func (a answers) Do(_, uri, _ string, body any) ([]byte, error) {
	for path, answer := range a {
		if strings.HasSuffix(uri, path) {
			return []byte(answer), nil
		}
	}
	return []byte{}, nil
}

func TestSuggestionsText(t *testing.T) {
	report, body, err := GetSuggestions(client.New(answers{
		"/overlay/size": `{"data":{"total":9,"smallest":1,"typical":3,"largest":9,"full":"compose_changed",
		  "added":[{"reason":"own_database","services":[{"repo":"a/b","name":"db"},{"repo":"a/c","name":"db"}]}]}}`,
		"/overlay/suggestions": `{"data":{
		  "stores":{"supported":true,"days":3,"days_needed":7,
		    "suggestions":[{"store":{"repo":"a/b","name":"redis"},"only_add":[{"repo":"a/b","name":"worker"}],"typical_now":5,"typical_then":2,"needs_shared_data":true}],
		    "approved":[{"store":{"repo":"a/b","name":"mq"},"only_add":[],"ended":[{"repo":"a/b","name":"web"}]}]},
		  "folders":{"suggestions":[{"repo":"a/b","folder":"docs","prs":4,"services":[{"name":"api","not_copied":false},{"name":"ci","not_copied":true}]}],
		    "approved":[{"repo":"a/b","folder":"client","services":["api"],"changed":["api"],"ended":[]}]},
		  "migration_paths":{"paths":["db/migrate"],"complete":false}}}`,
	}, nil), "id")
	if err != nil {
		t.Fatal(err)
	}
	checkText(t, report.String(),
		"runs 1 to 9 of 9 services, typically 3.\nSome run every service: compose changed.\n- added by own database: a/b:db, a/c:db\n",
		"- store a/b:redis: a changed service needs its own copy only with a/b:worker. A pull request would typically run 2 services instead of 5, if pull requests share",
		"- folder docs of a/b: do these need it? api, ci (its Dockerfile doesn't copy it). 4 pull requests changed it\n",
		"(migration_paths of the settings): db/migrate\n",
		"Not every repository could be searched",
		"for 3 of the 7 days",
		"- store a/b:mq: no service; no longer for a/b:web",
		"- folder client of a/b: not needed by api; doesn't count for api",
	)
	var whole struct {
		Data struct {
			Size, Suggestions map[string]any
		}
	}
	if err := json.Unmarshal(body, &whole); err != nil || whole.Data.Size["total"] != 9.0 || whole.Data.Suggestions["stores"] == nil {
		t.Errorf("err = %v, body %s", err, body)
	}
	checkText(t, (&Report{}).String(), "isn't known before the first build", "- none\n")
}

func TestDecision(t *testing.T) {
	for want, d := range map[string]Decision{
		`{"approve":true,"only_add":[{"repo":"a/b","name":"w"},{"repo":"a/c","name":"x"}],"store":{"repo":"a/b","name":"redis"}}`: {
			Action: "approve", Repo: "a/b", Store: "redis", Services: []string{"w", "a/c:x"}},
		`{"approve":false,"store":{"repo":"a/b","name":"redis"}}`: {Action: "withdraw", Repo: "a/b", Store: "redis"},
		`{"folder":"docs","repo":"a/b","services":["api"]}`:       {Action: "approve", Repo: "a/b", Folder: "docs", Services: []string{"api"}},
		`{"dismiss":true,"folder":"docs","repo":"a/b"}`:           {Action: "dismiss", Repo: "a/b", Folder: "docs"},
		`{"folder":"docs","repo":"a/b","withdraw":true}`:          {Action: "withdraw", Repo: "a/b", Folder: "docs"},
	} {
		body, err := d.body()
		if got, _ := json.Marshal(body); err != nil || string(got) != want {
			t.Errorf("got %s, %v, want %s", got, err, want)
		}
	}
	for name, d := range map[string]Decision{
		"no repo":              {Action: "approve", Store: "redis", Services: []string{"w"}},
		"neither":              {Action: "approve", Repo: "a/b", Services: []string{"w"}},
		"both":                 {Action: "approve", Repo: "a/b", Store: "s", Folder: "f", Services: []string{"w"}},
		"no action":            {Repo: "a/b", Store: "redis", Services: []string{"w"}},
		"no services":          {Action: "approve", Repo: "a/b", Folder: "docs"},
		"part of a withdrawal": {Action: "withdraw", Repo: "a/b", Folder: "docs", Services: []string{"api"}},
		"dismissed store":      {Action: "dismiss", Repo: "a/b", Store: "redis"},
		"empty service":        {Action: "approve", Repo: "a/b", Folder: "docs", Services: []string{":api"}},
		"another repository":   {Action: "approve", Repo: "a/b", Folder: "docs", Services: []string{"a/c:api"}},
	} {
		if err := d.Validate(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// The API answers without a body
	if err := Decide(client.New(answers{}, nil), "id", Decision{Action: "dismiss", Repo: "a/b", Folder: "docs"}); err != nil {
		t.Error(err)
	}
}

func TestSettingsSayWhatTheBaselineCantDo(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{"available":true,"header_test":{"tested_at":"2026-12-28T10:00:00Z","requests":[{"path":"/a","status":200},{"path":"/b","status":null}]},"services":[
	    {"repo":"a/b","name":"api","inherited":"auto","header":{"forwards":true,"dropped_to":[],"encrypted_to":["cart"]}},
	    {"repo":"a/b","name":"db","inherited":"auto","lock":"login_refused"},{"repo":"a/b","name":"db2","inherited":"auto","lock":"locked"}]}`), &s); err != nil {
		t.Fatal(err)
	}
	checkText(t, s.String(),
		"- Tested at 2026-12-28T10:00:00Z: /a 200, /b no answer\n",
		"- api: shared until it changes; calls cart over TLS, where the baggage header can't be read\n",
		"- db: shared until it changes; doesn't refuse schema changes (login refused)\n",
		"- db2: shared until it changes\n",
	)
}
