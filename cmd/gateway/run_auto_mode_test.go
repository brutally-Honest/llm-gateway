package main

import (
	"encoding/json"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// autoModeFixtures are spec 056's request bodies and answers: two auto-mode sessions, made
// from the Mac capture's shape with made-up text (testdata/auto_mode/README.md there).
const autoModeFixtures = "../../internal/clients/claudecode/testdata/auto_mode"

// autoModeCall is one fixture call: its request body and the upstream's answer.
type autoModeCall struct {
	name   string
	body   []byte
	answer upstreamAnswer
	status int
}

func autoModeCalls(t *testing.T, session string) []autoModeCall {
	t.Helper()
	dir := filepath.Join(autoModeFixtures, session)
	names, err := filepath.Glob(filepath.Join(dir, "[0-9][0-9]-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var calls []autoModeCall
	for _, name := range names {
		if strings.Contains(filepath.Base(name), ".answer.") {
			continue
		}
		base := strings.TrimSuffix(name, ".json")
		c := autoModeCall{name: filepath.Base(base), status: http.StatusOK}
		if c.body, err = os.ReadFile(name); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(base + ".answer.sse"); err == nil {
			c.answer = upstreamAnswer{contentType: "text/event-stream; charset=utf-8", body: b}
		} else if c.answer.body, err = os.ReadFile(base + ".answer.json"); err == nil {
			c.answer.contentType = "application/json"
		} else {
			t.Fatalf("%s: no answer", base)
		}
		if strings.Contains(c.name, "quota") {
			c.status = http.StatusTooManyRequests
		}
		calls = append(calls, c)
	}
	slices.SortFunc(calls, func(a, b autoModeCall) int { return strings.Compare(a.name, b.name) })
	return calls
}

// captureAutoModeSession reads the session captureAutoModeStore stores back through the UI
// API with the registered profiles.
func captureAutoModeSession(t *testing.T, session string) sideCallSession {
	t.Helper()
	r, err := store.OpenReader(captureAutoModeStore(t, session))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return readSideCallSession(t, r)
}

// captureAutoModeStore sends one fixture session through run as Claude Code sends it, stops
// the gateway, and returns the store directory.
func captureAutoModeStore(t *testing.T, session string) string {
	t.Helper()
	const (
		path = "/anthropic/v1/messages"
		key  = "00000000-0000-4000-8000-000000000056"
	)
	calls := autoModeCalls(t, session)
	dir := t.TempDir()
	var n atomic.Int32
	up := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		c := calls[int(n.Add(1))-1]
		w.Header().Set("Content-Type", c.answer.contentType)
		w.WriteHeader(c.status)
		_, _ = w.Write(c.answer.body)
	})
	g, url := servedWith(t, captureEnv(dir, up, nil))
	for i, c := range calls {
		code, err := do(t, http.MethodPost, url+path+"?beta=true", map[string]string{
			"Content-Type":             "application/json",
			"User-Agent":               "claude-cli/2.1.341 (external, cli)",
			"X-App":                    "cli",
			"Anthropic-Version":        "2023-06-01",
			"Anthropic-Beta":           mainBeta,
			"X-Claude-Code-Session-Id": key,
		}, string(c.body))
		if err != nil || code != c.status {
			t.Fatalf("%s: status %d, err %v; want %d", c.name, code, err, c.status)
		}
		g.waitQueued(path, i+1)
	}
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit code = %d, want 0", code)
	}
	return dir
}

// 056 AC18, AC21, AC22, AC25, AC28, AC31: each auto-mode session is one turn holding its
// typed prompt, both main calls and its own answer; the classifier calls are side calls by
// their kind's name, beside the 018 ones and the title call in either format; the sessions
// list counts one prompt, and the session is named by the title call's answer.
func TestRun_AutoModeClassifierCallsAreSideCalls(t *testing.T) {
	const (
		prompt = "Run this with your Bash tool and tell me what it printed: echo fixture-056"
		answer = "It printed `fixture-056`."
	)
	twoClassifiers := []string{"quota probe", "title generation", "auto-mode classifier (CLAUDE.md)",
		"auto-mode classifier (transcript)", "prompt suggestion"}
	for _, c := range []struct {
		session string
		side    []string
		calls   int
		title   string
	}{
		{"one_classifier", []string{"quota probe", "title generation", "auto-mode classifier (CLAUDE.md)", "prompt suggestion"}, 6, "Echo a word"},
		{"two_classifiers", twoClassifiers, 7, "Echo a word"},
		{"two_classifiers_new_title", twoClassifiers, 7, "Fixture echo check"},
	} {
		t.Run(c.session, func(t *testing.T) {
			s := captureAutoModeSession(t, c.session)
			var page struct {
				Turns []struct {
					N      int              `json:"n"`
					Prompt string           `json:"prompt"`
					Answer string           `json:"answer"`
					End    *json.RawMessage `json:"end"`
					Steps  []struct {
						N int `json:"n"`
					} `json:"steps"`
				} `json:"turns"`
			}
			getJSON(t, s.handler, "/api/sessions/"+s.row.ID+"/view", &page)
			v := s.view
			if v.Overview.Calls != c.calls || v.Overview.Turns != 1 || len(page.Turns) != 1 {
				t.Fatalf("calls %d, turns %d (%d listed); want %d calls, 1 turn", v.Overview.Calls, v.Overview.Turns, len(page.Turns), c.calls)
			}
			tr := page.Turns[0]
			if tr.Prompt != prompt || tr.Answer != answer || tr.End != nil || len(tr.Steps) != 2 {
				t.Errorf("turn = prompt %q answer %q end %v steps %d; want the typed prompt, its answer, no end mark, 2 steps",
					tr.Prompt, tr.Answer, tr.End != nil, len(tr.Steps))
			}
			var side []string
			for _, sc := range v.SideCalls {
				side = append(side, sc.Name)
			}
			if !slices.Equal(side, c.side) {
				t.Errorf("side calls = %q, want %q", side, c.side)
			}
			l := s.row.List
			if l.Prompts != 1 || l.MainCalls != 2 || l.SideCalls != len(c.side) {
				t.Errorf("row list = %+v, want 1 prompt, 2 main calls, %d side calls", l, len(c.side))
			}
			if s.row.Title != c.title || v.Overview.Title != c.title || v.Overview.TitleSource != "generated" {
				t.Errorf("title = row %q, page %q (%s); want %q, generated", s.row.Title, v.Overview.Title, v.Overview.TitleSource, c.title)
			}
			for q, want := range map[string]int{c.title: 1, "tools-used-before-summary": 0, "Write the title": 0} {
				var found struct {
					Items []json.RawMessage `json:"items"`
				}
				getJSON(t, s.handler, "/api/sessions?q="+neturl.QueryEscape(q), &found)
				if len(found.Items) != want {
					t.Errorf("search %q = %d sessions, want %d", q, len(found.Items), want)
				}
			}
			for _, sc := range v.SideCalls {
				var call struct {
					Facts struct {
						Thread struct{ Kind, Label string } `json:"thread"`
					} `json:"facts"`
				}
				getJSON(t, s.handler, "/api/sessions/"+s.row.ID+"/calls/"+sc.ExchangeID, &call)
				if th := call.Facts.Thread; th.Kind != "side" || th.Label != sc.Name {
					t.Errorf("call #%d thread = %+v, want side %q", sc.N, th, sc.Name)
				}
			}
		})
	}
}
