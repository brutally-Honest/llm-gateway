package ui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// appHook stores a hook event of session key that came from the app.
func appHook(e *digestEnv, key string, ev core.HarnessEvent, at int) {
	e.t.Helper()
	hookSeq++
	ev.SessionKey = key
	err := e.s.SaveHook(e.t.Context(), &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: hookSeq,
		ReceivedAt: baseTime.Add(time.Duration(at) * time.Second), Payload: []byte(`{}`), Event: ev, Source: core.SourceApp})
	if err != nil {
		e.t.Fatal(err)
	}
}

// sourceEnv is a terminal session "k", an app session "a", an app session "u" with hooks only,
// whose file was not read, and one call tied to no session.
func sourceEnv(t *testing.T) *digestEnv {
	e := splitEnv(t)
	seedTools(e) // "k" and "quiet", both in a terminal
	e.agentCall("a1", "a", "", "m1", 7, 40)
	appHook(e, "a", toolEvent(core.PhasePreTool, "x1", "sh", ""), 8)
	appHook(e, "a", timed(toolEvent(core.PhasePostTool, "x1", "sh", ""), 500), 9)
	appHook(e, "u", core.HarnessEvent{Phase: core.PhasePrompt, SourceName: "prompt"}, 12)
	e.turn("a", "", 20, 1)     // a turn of the app session
	e.turn("quiet", "", 30, 1) // and one of a terminal session
	e.agentCall("loose", "", "", "m1", 13, 900)
	return e
}

// numbers are the figures of one range read that add up across sources.
func numbers(t *testing.T, e *digestEnv, route, pick string) map[string]int64 {
	t.Helper()
	rec := e.get(route + "?since=" + sinceAt(0) + pick)
	if rec.Code != 200 {
		t.Fatalf("%s%s = %d %s", route, pick, rec.Code, rec.Body)
	}
	out := map[string]int64{}
	switch route {
	case "/api/today":
		var v todayJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out["sessions"], out["calls"], out["input"] = int64(v.Sessions), int64(v.Calls), value(v.Input)
		for _, n := range v.Hourly.Calls {
			out["hourly"] += int64(n)
		}
	case "/api/time":
		var v TimePage
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out["sessions"], out["turns"], out["clock"] = int64(v.Sessions), int64(v.Turns), v.ClockMS
	case "/api/costs":
		var v CostsPage
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out["calls"], out["input"] = int64(v.Total.Total.Calls), value(v.Total.Total.Input)
	case "/api/tools":
		var v ToolsPage
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out["sessions"] = int64(v.Sessions)
		for _, s := range v.Items {
			out["calls"] += int64(s.Calls)
		}
	}
	return out
}

// 076 AC19: terminal and app add up to all, except for what is tied to no session, which
// counts under all only.
func TestSource_AddsUp(t *testing.T) {
	e := sourceEnv(t)
	// the call tied to no session: one call with 900 tokens in
	loose := map[string]map[string]int64{
		"/api/today": {"calls": 1, "input": 900, "hourly": 1},
		"/api/costs": {"calls": 1, "input": 900},
	}
	for _, route := range []string{"/api/today", "/api/time", "/api/costs", "/api/tools"} {
		all, term, app := numbers(t, e, route, ""), numbers(t, e, route, "&source=terminal"), numbers(t, e, route, "&source=app")
		for k, v := range all {
			if term[k]+app[k]+loose[route][k] != v {
				t.Errorf("%s %s: terminal %d + app %d + untied %d != all %d", route, k, term[k], app[k], loose[route][k], v)
			}
		}
		if len(app) == 0 || app["sessions"]+app["calls"] == 0 {
			t.Errorf("%s counts nothing of the app: %v", route, app)
		}
		// with an account: every session here is of no known one
		for _, source := range []string{"terminal", "app"} {
			if got, want := numbers(t, e, route, "&account=unknown&source="+source), numbers(t, e, route, "&source="+source); !mapsEqual(got, want) {
				t.Errorf("%s unknown+%s = %v, want %v", route, source, got, want)
			}
			for k, v := range numbers(t, e, route, "&account=nobody&source="+source) {
				if v != 0 {
					t.Errorf("%s nobody+%s counts %s = %d", route, source, k, v)
				}
			}
		}
		for _, bad := range []string{"desktop", "App"} {
			rec := e.get(route + "?since=" + sinceAt(0) + "&source=" + bad)
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "source must be terminal or app") {
				t.Errorf("%s source=%s = %d %s", route, bad, rec.Code, rec.Body)
			}
		}
	}
}

func mapsEqual(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

type listed struct {
	Items []struct {
		Key    string  `json:"session_key"`
		Source *string `json:"source"`
		Unread bool    `json:"calls_unread"`
	} `json:"items"`
	App        bool `json:"app_sessions"`
	Unassigned int  `json:"unassigned_connections"`
}

func listSessionsOf(t *testing.T, e *digestEnv, query string) (keys []string, l listed) {
	t.Helper()
	rec := e.get("/api/sessions" + query)
	if rec.Code != 200 {
		t.Fatalf("%s = %d %s", query, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	for _, s := range l.Items {
		keys = append(keys, s.Key)
		if app := s.Key == "a" || s.Key == "u"; app != (s.Source != nil) || app && *s.Source != core.SourceApp {
			t.Errorf("%s: source of %s = %v", query, s.Key, s.Source)
		}
		if s.Unread != (s.Key == "u") {
			t.Errorf("%s: calls_unread of %s = %v", query, s.Key, s.Unread)
		}
	}
	slices.Sort(keys)
	return keys, l
}

// 076 AC18, AC20, AC22: the list takes the source, names it on each app row, says that app
// sessions exist whatever is picked, and does not take an unread one for one with no calls.
func TestSource_List(t *testing.T) {
	e := sourceEnv(t)
	// the rows are built in the background: ask until none is pending
	waitBuilt(t, e)
	for query, want := range map[string]string{
		"":                             "a k quiet u",
		"?source=terminal":             "k quiet",
		"?source=app":                  "a u",
		"?source=app&account=unknown":  "a u",
		"?source=app&account=nobody":   "",
		"?kind=hooks":                  "",
		"?kind=hooks&source=app":       "",
		"?q=nothing-has-this&source=a": "-",
	} {
		if want == "-" {
			if rec := e.get("/api/sessions" + query); rec.Code != 400 {
				t.Errorf("%s = %d", query, rec.Code)
			}
			continue
		}
		keys, l := listSessionsOf(t, e, query)
		if got := strings.Join(keys, " "); got != want || !l.App {
			t.Errorf("%q = %q (app %v), want %q", query, got, l.App, want)
		}
	}
	if rec := e.get("/api/sessions?offset=1&source=app"); rec.Code != 400 {
		t.Errorf("offset with a source = %d", rec.Code)
	}
}

// waitBuilt asks for the list until every row's facts are built.
func waitBuilt(t *testing.T, e *digestEnv) {
	t.Helper()
	if _, err := e.d.Sessions(t.Context(), SessionsQuery{Since: at(0), Limit: 10}); err != nil {
		t.Fatal(err)
	}
}

// Without an app session, nothing about a source is in an answer.
func TestSource_TerminalOnlyListSaysNothing(t *testing.T) {
	e := splitEnv(t)
	seedTools(e)
	body := e.get("/api/sessions").Body.String()
	for _, field := range []string{`"source"`, `"client_version"`, `"calls_unread"`, `"app_sessions"`} {
		if strings.Contains(body, field) {
			t.Errorf("the list holds %s", field)
		}
	}
}

// 076 AC17, AC23: an export names the origin of a call that did not come from the proxy, and
// where its session ran; one of a proxied session holds neither.
func TestSource_ExportNamesTheOrigin(t *testing.T) {
	e := sourceEnv(t)
	start := baseTime.Add(40 * time.Second)
	_, err := e.s.SaveFileRead(t.Context(), store.FileRead{
		Session: store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "u"}, State: store.ReadOK, ClientVersion: "9.8.7",
		Calls: []store.FileCall{{Status: core.ParseOK,
			Events: []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"m1"}`)},
				{Seq: 1, Kind: core.KindUsage, Payload: []byte(`{"input_tokens":5,"output_tokens":1}`)}},
			Exchange: &core.Exchange{RequestID: "f1", PrincipalID: core.PrincipalLocal,
				Protocol: "test", Client: "cc", SessionKey: "u", Start: start, End: start.Add(time.Second), Origin: core.OriginSessionFile}}}})
	if err != nil {
		t.Fatal(err)
	}
	export := func(key string) string {
		rec := e.get("/api/sessions/" + acctID(key) + "/export?format=json")
		if rec.Code != 200 {
			t.Fatalf("export %s = %d %s", key, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	for _, want := range []string{`"origin": "session_file"`, `"source": "app"`, `"client_version": "9.8.7"`, `"version": 1,`} {
		if body := export("u"); !strings.Contains(body, want) {
			t.Errorf("the app session's export lacks %s", want)
		}
	}
	for _, field := range []string{`"origin"`, `"source": "app"`, `"client_version"`} {
		if strings.Contains(export("k"), field) {
			t.Errorf("a proxied session's export holds %s", field)
		}
	}
}

// 076 AC15: a session whose file is not understood has no totals in its row, only calls.
func TestSource_NotUnderstoodHasNoTotals(t *testing.T) {
	e := sourceEnv(t)
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "a"}
	row := func() sessionSummary {
		t.Helper()
		c := e.d.Reader.WithContext(t.Context())
		src, err := rowSourceOf(c, store.SessionRow{PrincipalID: id.Principal, Client: id.Client, SessionKey: id.Key})
		if err != nil {
			t.Fatal(err)
		}
		v := int64(40)
		s := sessionSummary{Usage: usageJSON{Calls: 2, Reporting: 2, Input: counterJSON{Value: &v}}}
		s.from(src)
		return s
	}
	if s := row(); s.Usage.Input.Value == nil {
		t.Errorf("before: %+v", s.Usage)
	}
	if _, err := e.s.SaveFileRead(t.Context(), store.FileRead{Session: id, State: store.ReadUnknown}); err != nil {
		t.Fatal(err)
	}
	if s := row(); s.Usage.Input.Value != nil || !s.Usage.Incomplete || s.Usage.Cost.Priced != 0 || s.Usage.Calls != 2 {
		t.Errorf("after: %+v", s.Usage)
	}
}
