package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Secret alerts through the session view, the list, the export and the disk cache (spec 063).

const awsKeyFormat = "AWS access key"

// secretUIRules is a client that says which files a tool call names and what a tool's end
// hook carries.
type secretUIRules struct{ oracleRules }

func (secretUIRules) ToolTargets(_ string, input []byte) ([]string, string) {
	var in struct {
		FilePath string `json:"file_path"`
		Command  string `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil, ""
	}
	if in.FilePath != "" {
		return []string{in.FilePath}, ""
	}
	return nil, in.Command
}

func (secretUIRules) ToolOutputOf(payload []byte) (string, bool) {
	var v struct {
		Response string `json:"tool_response"`
	}
	if json.Unmarshal(payload, &v) != nil || v.Response == "" {
		return "", false
	}
	return v.Response, true
}

func secretClients() map[string]ClientRules {
	return map[string]ClientRules{"cc": secretUIRules{}, oracleClient: secretUIRules{}}
}

func newSecretRules(t *testing.T, ignore ...string) *secretscan.Rules {
	t.Helper()
	r, err := secretscan.New(secretscan.Options{IgnorePaths: ignore})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// secretEnv is a store and a UI over it with an on-disk cache; restart opens it again with
// other rules and empty memory, as a new process would.
type secretEnv struct {
	*digestEnv
	now  time.Time
	dep  Deps
	srv  http.Handler
	logs []*observer.ObservedLogs
	stop func()
}

func newSecretEnv(t *testing.T) *secretEnv {
	t.Helper()
	return &secretEnv{digestEnv: newDigestEnv(t, secretClients()), now: baseTime.Add(time.Hour)}
}

func (e *secretEnv) restart(rules *secretscan.Rules) {
	e.t.Helper()
	if e.stop != nil {
		e.stop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	zcore, logs := observer.New(zap.DebugLevel)
	e.logs = append(e.logs, logs)
	log := zap.New(zcore)
	vs := ViewSettings{Rules: secretClients(), Secrets: rules}
	disk, err := OpenDiskCache(ctx, e.dir, "v1", vs, e.d.Reader, log, observability.NewMetrics("test"))
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	dep := Deps{Addr: addr, Reader: e.d.Reader, Rules: vs.Rules, Secrets: rules, Ctx: ctx, Log: log,
		Digests: NewDigestCache(ctx, log).WithDisk(disk), Timelines: NewTimelineCache(ctx, log), Views: NewViewCache(),
		Disk: disk, Now: func() time.Time { return e.now }}
	e.dep, e.srv = dep, Handler(dep)
	done := false
	e.stop = func() {
		if done {
			return
		}
		done = true
		bg := context.Background()
		built := dep.Views.Wait(bg) && dep.Digests.Wait(bg) && dep.Timelines.Wait(bg)
		disk.flush(bg)
		cancel()
		if !built || !disk.Wait(bg) {
			e.t.Error("background work did not finish")
		}
	}
	e.t.Cleanup(e.stop)
}

func (e *secretEnv) body(path string) []byte {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+addr+path, nil))
	if rec.Code != 200 {
		e.t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

type secretViewDoc struct {
	Secrets []struct {
		What string `json:"what"`
	} `json:"secrets"`
}

func (e *secretEnv) view() secretViewDoc {
	e.t.Helper()
	var v secretViewDoc
	if err := json.Unmarshal(e.body("/api/sessions/"+sid()+"/view"), &v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func whats(v secretViewDoc) []string {
	out := []string{}
	for _, s := range v.Secrets {
		out = append(out, s.What)
	}
	return out
}

// list is the settled answer of the sessions list to query.
func (e *secretEnv) list(query string) (raw []byte, items []map[string]any) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw = e.body("/api/sessions" + query)
		var p sessPage
		if err := json.Unmarshal(raw, &p); err != nil {
			e.t.Fatal(err)
		}
		pending := p.Checking > 0
		for _, it := range p.Items {
			pending = pending || it["pending"] == true
		}
		if !pending {
			return raw, p.Items
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%s: rows still pending after 10 s", query)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// secretWords is the secret entry of a list row's look_kinds, "" when it has none.
func secretWords(row map[string]any) string {
	list, _ := row["list"].(map[string]any)
	kinds, _ := list["look_kinds"].([]any)
	for _, k := range kinds {
		if m, ok := k.(map[string]any); ok && m["kind"] == "secret_touched" {
			return fmt.Sprintf("%v %v", m["count"], m["words"])
		}
	}
	return ""
}

func (e *secretEnv) wantRow(step, want string) {
	e.t.Helper()
	_, items := e.list("")
	if len(items) != 1 || secretWords(items[0]) != want {
		e.t.Errorf("%s: list rows = %v, want one with secrets %q", step, items, want)
	}
}

// alertSession is one call whose prompt holds a key and whose tool has read .env.
func (e *secretEnv) alertSession() {
	e.callWith("a", 1, false, []toolSpec{{"Read", `{"file_path":"/w/.env"}`}},
		"user:use "+secretscantest.Value(awsKeyFormat, 21))
	e.toolHooks("PORT=8080")
}

func sameSet(a, b []string) bool {
	count := map[string]int{}
	for _, s := range a {
		count[s]++
	}
	for _, s := range b {
		count[s]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return len(a) == len(b)
}

// AC9: a session cached on disk gets the alerts of the settings the gateway now starts
// with: off to on, on to other paths, on to off.
func TestSecretAlerts_CachedSessionFollowsTheSettings(t *testing.T) {
	both := []string{"Read /w/.env", awsKeyFormat + " in a prompt"}
	none := []string{}
	e := newSecretEnv(t)
	e.alertSession()
	for i, step := range []struct {
		name  string
		rules *secretscan.Rules
		want  []string
		row   string
	}{
		{"alerts off", nil, none, ""},
		{"alerts on", newSecretRules(t), both, "2 secrets touched"},
		{"a path ignored", newSecretRules(t, ".env"), both[1:], "1 secret touched"},
		{"alerts off again", nil, none, ""},
		{"alerts on again", newSecretRules(t), both, "2 secrets touched"},
	} {
		e.restart(step.rules)
		row := step.row
		if row != "" {
			row = row[:1] + " " + row // the count, then the words
		}
		if i%2 == 1 { // the list is asked first on odd steps, the session on even ones
			e.wantRow(step.name+", list first", row)
		}
		if got := whats(e.view()); !sameSet(got, step.want) {
			t.Errorf("%s: secrets = %q, want %q", step.name, got, step.want)
		}
		e.wantRow(step.name, row)
	}
}

// AC9: a live session that gets a new call keeps the old alert and gains the new one.
func TestSecretAlerts_LiveSessionGainsAnAlert(t *testing.T) {
	e := newSecretEnv(t)
	e.now = baseTime.Add(5 * time.Second)
	e.restart(newSecretRules(t))
	first := "user:use " + secretscantest.Value(awsKeyFormat, 22)
	e.call("a", 1, 0, 1, first)
	if got, want := whats(e.view()), []string{awsKeyFormat + " in a prompt"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first view: secrets = %q, want %q", got, want)
	}
	e.call("b", 2, 0, 1, first, "assistant:ok", "user:and "+secretscantest.Value("GitHub token", 23))
	want := []string{awsKeyFormat + " in a prompt", "GitHub token in a prompt"}
	deadline := time.Now().Add(10 * time.Second)
	v := e.view()
	for !reflect.DeepEqual(whats(v), want) {
		if time.Now().After(deadline) {
			t.Fatalf("secrets = %q, want %q", whats(v), want)
		}
		time.Sleep(5 * time.Millisecond)
		v = e.view()
	}
	if n := e.dep.Timelines.buildCounts()["incremental"]; n == 0 {
		t.Errorf("no incremental build: %v", e.dep.Timelines.buildCounts())
	}
}

// AC9 (spec 040 AC1): with secrets on, the incremental build gives the same entries and the
// same view as a full one, after each step.
func TestSecretAlerts_IncrementalEqualsFull(t *testing.T) {
	ie := newIncEnv(t)
	vd := ViewSettings{Rules: secretClients(), Secrets: newSecretRules(t)}
	client := vd.Rules[oracleClient]

	conv := &oConv{}
	conv.user("use " + secretscantest.Value(awsKeyFormat, 24))
	read := oItem{role: "assistant", text: "reading",
		uses: []oTool{{id: "tu_1", name: "Read", input: `{"file_path":"/w/.env"}`}}}
	steps := []oracleStep{ie.w.call(conv.call("c1", 10000, read), core.ParseOK)}
	conv.result()
	conv.items[len(conv.items)-1].results[0].out = "TOKEN=" + secretscantest.Value("GitHub token", 25)
	steps = append(steps, ie.w.call(conv.call("c2", 20000, oReply("c2", "Bash")), core.ParseOK))
	conv.result()
	steps = append(steps, ie.w.call(conv.call("c3", 30000, oText("c3")), core.ParseOK))
	conv.user("thanks")
	steps = append(steps, ie.w.call(conv.call("c4", 40000, oText("c4")), core.ParseOK))

	var prev *builtSession
	var last []string
	incremental := 0
	for _, st := range steps {
		ie.apply(st)
		inc, info, err := buildSessionInc(ie.c, ie.who, client, vd.buildOptions(), prev)
		if err != nil {
			t.Fatal(err)
		}
		if info.Incremental {
			incremental++
		}
		full, err := buildSession(ie.c, ie.who, client, vd.buildOptions())
		if err != nil {
			t.Fatal(err)
		}
		sameBuild(t, inc, full)
		vInc, err := vd.sessionView(ie.c, ie.who, inc, nil, true, "v")
		if err != nil {
			t.Fatal(err)
		}
		vFull, err := vd.sessionView(ie.c, ie.who, full, nil, true, "v")
		if err != nil {
			t.Fatal(err)
		}
		if d := oracleDiff("view", vInc, vFull); d != "" {
			t.Fatalf("%s: %s", st.desc, d)
		}
		last = nil
		for _, s := range vInc.Secrets {
			last = append(last, s.What)
		}
		prev = &inc
	}
	if incremental == 0 {
		t.Error("the incremental path never ran")
	}
	want := []string{awsKeyFormat + " in a prompt", "Read /w/.env", "GitHub token in a tool result"}
	if !sameSet(last, want) {
		t.Errorf("secrets = %q, want %q", last, want)
	}
}

func (e *secretEnv) exportBody(rules *secretscan.Rules, format string) []byte {
	e.t.Helper()
	vs := ViewSettings{Rules: secretClients(), Secrets: rules}
	f, err := exportAt(e.t.Context(), e.d.Reader, vs, sid(), export.Options{Format: format}, e.now)
	if err != nil {
		e.t.Fatal(err)
	}
	return f.Body
}

// secretsIn finds the first "secrets" member anywhere in a decoded JSON document.
func secretsIn(v any) (any, bool) { return find(v, "secrets") }

// find is the first value under key anywhere in a decoded JSON document.
func find(v any, key string) (any, bool) {
	var children []any
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x[key]; ok {
			return s, true
		}
		for _, c := range x {
			children = append(children, c)
		}
	case []any:
		children = x
	}
	for _, c := range children {
		if s, ok := find(c, key); ok {
			return s, true
		}
	}
	return nil, false
}

// AC10: the session view and the JSON export carry the same `secrets`.
func TestSecretAlerts_ViewAndExportCarryTheSame(t *testing.T) {
	e := newSecretEnv(t)
	e.alertSession()
	rules := newSecretRules(t)
	e.restart(rules)
	var view, file any
	if err := json.Unmarshal(e.body("/api/sessions/"+sid()+"/view"), &view); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(e.exportBody(rules, export.FormatJSON), &file); err != nil {
		t.Fatal(err)
	}
	a, okView := secretsIn(view)
	b, okFile := secretsIn(file)
	if !okView || !okFile {
		t.Fatalf("secrets: in the view %v, in the export %v", okView, okFile)
	}
	if list, _ := a.([]any); len(list) != 2 {
		t.Errorf("view secrets = %v, want two", a)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("view and export differ:\n%v\n%v", a, b)
	}
}

// AC11: a list row counts "1 secret touched" and the "Needs a look" filter finds the
// session, and only it.
func TestSecretAlerts_ListAndFilter(t *testing.T) {
	e := newSecretEnv(t)
	e.callWith("a", 1, false, []toolSpec{{"Read", `{"file_path":"/w/.env"}`}}, "user:go")
	e.toolHooks("PORT=8080")
	e.save("o", "quiet", "cc", 2)
	e.restart(newSecretRules(t))
	_, items := e.list("?kind=look")
	if len(items) != 1 {
		t.Fatalf("kind=look = %v, want the one session", items)
	}
	if got := secretWords(items[0]); got != "1 1 secret touched" {
		t.Errorf("row = %v, want 1 secret touched", items[0]["list"])
	}
}

// AC13: a blocked read is in the view, the export and the list as an attempt, and in none of
// them as a secret touched.
func TestSecretAlerts_BlockedAttempt(t *testing.T) {
	e := newSecretEnv(t)
	e.callWith("a", 1, false, []toolSpec{{"Read", `{"file_path":"/w/.env"}`}}, "user:go")
	e.hook(core.PhasePreTool, "{}", 2)
	e.hook(core.PhasePermissionDenied, "{}", 3)
	rules := newSecretRules(t)
	e.restart(rules)
	for name, body := range map[string][]byte{"view": e.body("/api/sessions/" + sid() + "/view"), "export": e.exportBody(rules, export.FormatJSON)} {
		var doc any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		touched, _ := find(doc, "secrets")
		tried, _ := find(doc, "secret_attempts")
		list, _ := tried.([]any)
		if len(list) != 1 || list[0].(map[string]any)["what"] != "Tried to read /w/.env (blocked)" || !reflect.DeepEqual(touched, []any{}) {
			t.Errorf("%s: secrets = %v, secret_attempts = %v; want none and one", name, touched, tried)
		}
	}
	_, items := e.list("?kind=look")
	if len(items) != 1 {
		t.Fatalf("kind=look = %v, want the one session", items)
	}
	raw, _ := json.Marshal(items[0]["list"])
	if secretWords(items[0]) != "" || !strings.Contains(string(raw), `"words":"1 secret attempt"`) {
		t.Errorf("row = %s, want 1 secret attempt and no secret touched", raw)
	}
}

// resultSession is one Bash call whose result, carried by a second call, is out.
func (e *secretEnv) resultSession(out string) {
	e.t.Helper()
	e.callWith("a", 1, false, []toolSpec{{"Bash", `{"command":"env"}`}}, "user:go")
	e.save("r", "k", "cc", 3)
	raw, err := json.Marshal(out)
	if err != nil {
		e.t.Fatal(err)
	}
	evs := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"m1"}`)}}
	contents := []core.Content{{Hash: sha(out), Bytes: raw}}
	// the second call resends the history, as a client does
	for i, m := range []string{"user:go", "assistant:ran"} {
		role, txt, _ := strings.Cut(m, ":")
		bh := sha(fmt.Sprintf("r-%d", i))
		block, err := json.Marshal(map[string]string{"type": "text", "text": txt})
		if err != nil {
			e.t.Fatal(err)
		}
		mh := sha("m-" + m)
		contents = append(contents, core.Content{Hash: bh, Bytes: block}, core.Content{Hash: mh, Bytes: []byte(mh)})
		p, err := json.Marshal(map[string]any{"role": role, "blocks": []map[string]string{{"hash": bh, "type": "text"}}})
		if err != nil {
			e.t.Fatal(err)
		}
		evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindMessage, ContentHash: mh, Payload: p})
	}
	evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindToolResult, ToolCallID: "t-a-0",
		ContentHash: sha(out), Payload: []byte(`{"is_error":false}`)})
	if err := e.s.SaveParse(e.t.Context(), "r", core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		e.t.Fatal(err)
	}
}

// toolHooks stores the hooks of the session's one tool call; the end hook carries out.
func (e *secretEnv) toolHooks(out string) {
	e.t.Helper()
	payload, err := json.Marshal(map[string]string{"tool_response": out})
	if err != nil {
		e.t.Fatal(err)
	}
	e.hook(core.PhasePreTool, "{}", 2)
	e.hook(core.PhasePostTool, string(payload), 3)
}

// hook stores one hook event of the session's one tool call, at seconds after baseTime.
func (e *secretEnv) hook(phase core.HarnessPhase, payload string, at int) {
	e.t.Helper()
	hookSeq++
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: hookSeq,
		ReceivedAt: baseTime.Add(time.Duration(at) * time.Second), Payload: []byte(payload),
		Event: core.HarnessEvent{Phase: phase, SessionKey: "k", ToolCallID: "t-a-0"}}
	if err := e.s.SaveHook(e.t.Context(), rec); err != nil {
		e.t.Fatal(err)
	}
}

// AC6, E3, E4: a session whose only copy of a value is past the cut of a tool result, or in
// a hook payload, shows the alert, and no part of the value is in any response, export,
// cache file or log line.
func TestSecretAlerts_NoPartOfTheValueAnywhere(t *testing.T) {
	padding := strings.Repeat("line of output ", entryCut/15+100)
	for name, seed := range map[string]func(e *secretEnv, value string){
		"past the cut": func(e *secretEnv, value string) { e.resultSession(padding + value) },
		"in a hook payload": func(e *secretEnv, value string) {
			e.callWith("a", 1, false, []toolSpec{{"Bash", `{"command":"env"}`}}, "user:go")
			e.toolHooks(value)
		},
	} {
		t.Run(name, func(t *testing.T) {
			value := secretscantest.Value(awsKeyFormat, 26)
			random := value[4:]
			e := newSecretEnv(t)
			seed(e, value)
			rules := newSecretRules(t)
			e.restart(rules)

			out := map[string]string{}
			out["view"] = string(e.body("/api/sessions/" + sid() + "/view"))
			raw, _ := e.list("")
			out["list"] = string(raw)
			raw, _ = e.list("?kind=look")
			out["look filter"] = string(raw)
			out["JSON export"] = string(e.exportBody(rules, export.FormatJSON))
			out["Markdown export"] = string(e.exportBody(rules, export.FormatMarkdown))
			if !strings.Contains(out["view"], "secret_touched") {
				t.Errorf("no alert in the view: %s", out["view"])
			}
			e.stop() // writes what is queued

			files := 0
			err := filepath.WalkDir(filepath.Join(e.dir, diskDirName), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(path) // a header line and JSON, not compressed
				files++
				out["cache file "+filepath.Base(filepath.Dir(path))+"/"+d.Name()] = string(b)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if files < 3 { // the high-water file, a view and a list row
				t.Errorf("%d cache files, want a view and a list row", files)
			}
			for _, logs := range e.logs {
				for i, l := range logs.All() {
					out[fmt.Sprintf("log line %d", i)] = l.Message + fmt.Sprint(l.ContextMap())
				}
			}
			for what, text := range out {
				for i := 0; i+8 <= len(random); i++ {
					if strings.Contains(text, random[i:i+8]) {
						t.Errorf("%s holds a part of the value", what)
						break
					}
				}
			}
		})
	}
}
