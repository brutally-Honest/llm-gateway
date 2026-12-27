package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// sessionReadStore holds several made-up sessions, a hostile one among them; ids maps each
// by name.
func sessionReadStore(t *testing.T) (dir string, ids map[string]string) {
	t.Helper()
	dir = t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ids = map[string]string{
		"four":   sessionfixtures.FourRows(t, s),
		"nested": sessionfixtures.NestedSubagent(t, s),
		"old":    sessionfixtures.StartedWithAgent(t, s),
	}
	seedSession060(t, s, func(d time.Duration) time.Time { return sessionfixtures.Start.Add(-d) })
	ids["hostile"] = sessionURLID("local", "claude-code", `../../etc/passwd"; x=.md`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, ids
}

// readRunCmd runs a command on the store with a stdin that fails the test when read.
func readRunCmd(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(t.Context(), deps{args: args, stdout: &out, stderr: &errOut, stdin: noRead{t},
		lookupEnv: func(k string) (string, bool) {
			if k == "GATEWAY_CAPTURE_DIR" {
				return dir, true
			}
			return "", false
		}})
	return code, out.String(), errOut.String()
}

// apiGet is the body the page's API answers path with, on the same store and settings as a
// command.
func apiGet(t *testing.T, dir, path string) []byte {
	t.Helper()
	adapters, _ := registered()
	cfg, _, ok := loadConfig(zap.NewNop(), "", func(string) (string, bool) { return "", false }, adapters)
	if !ok {
		t.Fatal("no default config")
	}
	registerCostBooks()
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	d := ui.ReadDeps(t.Context(), r, viewSettings(cfg))
	d.Addr = "127.0.0.1:7199" // the guard's host; nothing listens
	h := ui.Handler(d)
	// rows of the list may be pending at first; ask until their facts are read
	for limit := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://"+d.Addr+path, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, res.Code, res.Body)
		}
		if !bytes.Contains(res.Body.Bytes(), []byte(`"pending":true`)) {
			return res.Body.Bytes()
		}
		if time.Now().After(limit) {
			t.Fatalf("GET %s: rows stay pending", path)
		}
	}
}

// pick is the object raw with only the members named, in that order, byte for byte; a
// member raw has not is left out.
func pick(t *testing.T, raw []byte, names ...string) string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range names {
		if v, ok := m[n]; ok {
			out = append(out, `"`+n+`":`+string(v))
		}
	}
	return "{" + strings.Join(out, ",") + "}"
}

// without is raw with every member called one of names removed, at any depth, the rest
// byte for byte and in order.
func without(t *testing.T, raw []byte, names ...string) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, err := dec.Token()
	if err != nil {
		t.Fatal(err)
	}
	d, isDelim := open.(json.Delim)
	if !isDelim {
		return string(raw)
	}
	var parts []string
next:
	for dec.More() {
		key := ""
		if d == '{' {
			k, err := dec.Token()
			if err != nil {
				t.Fatal(err)
			}
			key = k.(string)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if key == n {
				continue next
			}
		}
		part := without(t, v, names...)
		if d == '{' {
			part = `"` + key + `":` + part
		}
		parts = append(parts, part)
	}
	closing := "]"
	if d == '{' {
		closing = "}"
	}
	return d.String() + strings.Join(parts, ",") + closing
}

// modelsByName is a row with its models sorted by name and every other byte as it was. The
// fixtures' models are all known.
func modelsByName(t *testing.T, row json.RawMessage) json.RawMessage {
	t.Helper()
	var r struct {
		Models json.RawMessage `json:"models"`
	}
	var names []string
	if err := json.Unmarshal(row, &r); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(r.Models, &names); err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	sorted, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Replace(row, append([]byte(`"models":`), r.Models...), append([]byte(`"models":`), sorted...), 1)
}

type readDocument struct {
	Format  string            `json:"format"`
	Version int               `json:"version"`
	Since   string            `json:"since"`
	Total   int               `json:"total"`
	Title   string            `json:"title"`
	ID      string            `json:"session_id"`
	Split   json.RawMessage   `json:"split"`
	Items   []json.RawMessage `json:"items"`
}

func readJSON(t *testing.T, dir string, args ...string) (readDocument, string) {
	t.Helper()
	code, out, errOut := readRunCmd(t, dir, append(args, "--json")...)
	var doc readDocument
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK || doc.Version != 1 {
		t.Fatalf("%v: exit %d, %v, %s%s", args, code, err, out, errOut)
	}
	return doc, out
}

const allTime = "2026-01-01T00:00:00Z"

// 070 AC17: the rows of `gateway sessions --json` are the bytes of GET /api/sessions, but for
// the order of the models: by name here, the main agent's most used first in the list (074).
func TestSessionsCommand_RowsAreTheAPIs(t *testing.T) {
	dir, _ := sessionReadStore(t)
	doc, out := readJSON(t, dir, "sessions", "--since", allTime)
	var page struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(apiGet(t, dir, "/api/sessions"), &page); err != nil {
		t.Fatal(err)
	}
	if doc.Format != "llm-gateway.sessions" || doc.Since != allTime || doc.Total != page.Total || len(doc.Items) != len(page.Items) ||
		!strings.HasPrefix(out, `{"format":"llm-gateway.sessions","version":1,"since":"`+allTime+`","items":[`) {
		t.Fatalf("doc %+v, api %d of %d rows\n%.300s", doc, len(page.Items), page.Total, out)
	}
	reordered := 0
	for i := range page.Items {
		row := modelsByName(t, page.Items[i])
		if !bytes.Equal(row, page.Items[i]) {
			reordered++
		}
		page.Items[i] = row
	}
	if reordered == 0 {
		t.Error("the list names every session's models by name")
	}
	for i := range doc.Items {
		if !bytes.Equal(doc.Items[i], page.Items[i]) {
			t.Errorf("row %d:\n%s\nAPI:\n%s", i, doc.Items[i], page.Items[i])
		}
	}
	one, _ := readJSON(t, dir, "sessions", "--since", allTime, "--limit", "1")
	if len(one.Items) != 1 || one.Total != page.Total || !bytes.Equal(one.Items[0], page.Items[0]) {
		t.Errorf("--limit 1: %d rows of %d", len(one.Items), one.Total)
	}
	none, out := readJSON(t, dir, "sessions", "--since", "2027-01-01T00:00:00Z")
	if none.Total != 0 || !strings.Contains(out, `"items":[]`) {
		t.Errorf("no session in range: %s", out)
	}
}

// 070 AC17: the commands work while a gateway holds the store open for writing.
func TestSessionCommands_WhileTheStoreIsWritten(t *testing.T) {
	dir, ids := sessionReadStore(t)
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, args := range [][]string{{"sessions", "--since", allTime}, {"turns", ids["four"]}, {"agents", ids["four"]}} {
		readJSON(t, dir, args...)
	}
}

// 070 AC17: `gateway turns` and `gateway agents` carry the view's bytes, field order
// included.
func TestTurnsAndAgentsCommands_AreTheViews(t *testing.T) {
	dir, ids := sessionReadStore(t)
	for name, id := range ids {
		var view struct {
			Overview struct {
				Title string          `json:"title"`
				Split json.RawMessage `json:"split"`
			} `json:"overview"`
			Turns  []json.RawMessage `json:"turns"`
			Agents []json.RawMessage `json:"agents"`
		}
		if err := json.Unmarshal(apiGet(t, dir, "/api/sessions/"+id+"/view"), &view); err != nil {
			t.Fatal(err)
		}
		turns, _ := readJSON(t, dir, "turns", id)
		if turns.Format != "llm-gateway.turns" || turns.ID != id || turns.Title != view.Overview.Title || len(turns.Items) != len(view.Turns) {
			t.Fatalf("%s turns: %+v, view has %d", name, turns, len(view.Turns))
		}
		for i, raw := range view.Turns {
			want := pick(t, raw, "n", "kind", "title", "at", "clock_ms", "model_ms", "tool_ms", "wait_ms", "counts", "agents", "running")
			if got := string(turns.Items[i]); got != want {
				t.Errorf("%s turn %d:\n%s\nview:\n%s", name, i, got, want)
			}
		}
		agents, out := readJSON(t, dir, "agents", id)
		split := string(view.Overview.Split)
		if split == "" {
			split = "null"
		}
		if agents.Format != "llm-gateway.agents" || agents.Title != view.Overview.Title || string(agents.Split) != split ||
			len(agents.Items) != len(view.Agents) || !strings.Contains(out, `"items":[`) {
			t.Fatalf("%s agents: %s", name, out)
		}
		for i, raw := range view.Agents {
			if got, want := string(agents.Items[i]), without(t, raw, "hash", "steps", "hook_tools"); got != want {
				t.Errorf("%s agent %d:\n%s\nview:\n%s", name, i, got, want)
			}
		}
	}
}

// 070 AC17: the text output says states in words, names nested sub-agents under their
// parent, and lets no control or format character of a stored text reach the terminal.
func TestSessionCommands_Text(t *testing.T) {
	dir, ids := sessionReadStore(t)
	for _, c := range []struct {
		args  []string
		parts []string
	}{
		{[]string{"sessions", "--since", allTime}, []string{"LAST ACTIVITY", "ended", ids["four"], "Review the three packages."}},
		{[]string{"turns", ids["four"]}, []string{"command", "prompt", "ended", "Summarise the reviews."}},
		{[]string{"agents", ids["nested"]}, []string{"Main agent", "  ↳ Check the docs", "done", "claude-made-up-1"}},
		{[]string{"agents", ids["hostile"]}, []string{"No subagents in this session."}},
		{[]string{"turns", ids["hostile"]}, []string{"Second prompt"}},
	} {
		code, out, errOut := readRunCmd(t, dir, c.args...)
		if code != exitOK {
			t.Fatalf("%v: exit %d, %s", c.args, code, errOut)
		}
		for _, p := range c.parts {
			if !strings.Contains(out, p) {
				t.Errorf("%v: no %q in:\n%s", c.args, p, out)
			}
		}
		for _, r := range out {
			if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029') {
				t.Errorf("%v: %U reached the output", c.args, r)
			}
		}
	}
}

// 070 AC17: a bad argument and an unknown session are one error document with a stable code.
func TestSessionCommands_Errors(t *testing.T) {
	dir, ids := sessionReadStore(t)
	for _, c := range []struct {
		args []string
		code string
		exit int
	}{
		{[]string{"sessions", "x"}, readErrUsage, exitConfig},
		{[]string{"sessions", "--limit", "0"}, readErrUsage, exitConfig},
		{[]string{"sessions", "--since", "soon"}, readErrUsage, exitConfig},
		{[]string{"turns"}, readErrUsage, exitConfig},
		{[]string{"turns", ids["four"], "b"}, readErrUsage, exitConfig},
		{[]string{"agents"}, readErrUsage, exitConfig},
		{[]string{"turns", "nothing"}, readErrNoSession, exitRuntime},
		{[]string{"agents", sessionURLID("local", "claude-code", "absent")}, readErrNoSession, exitRuntime},
	} {
		code, out, _ := readRunCmd(t, dir, append(c.args, "--json")...)
		if code != c.exit || !strings.HasPrefix(out, `{"format":"llm-gateway.error","version":1,"error":{"code":"`+c.code+`"`) {
			t.Errorf("%v: exit %d, %s", c.args, code, out)
		}
	}
}
