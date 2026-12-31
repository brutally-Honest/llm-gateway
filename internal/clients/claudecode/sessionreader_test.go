package claudecode_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/protocols/anthropic"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

const client = claudecode.Name

// rig is a store, a config folder and a reader over them.
type rig struct {
	t     *testing.T
	st    *store.Store
	r     *store.Reader
	rd    *sessionfile.Reader
	root  string // <config folder>/projects
	start time.Time
	// What the reader is given at the next restart.
	rec    sessionfile.Recording
	wait   time.Duration
	broken *brokenStore

	parsers atomic.Int32 // how many files were begun from their start
}

// countedFormat counts the parsers it makes.
type countedFormat struct {
	claudecode.SessionFormat
	n *atomic.Int32
}

func (c countedFormat) NewParser(agent string) sessionfile.Parser {
	c.n.Add(1)
	return c.SessionFormat.NewParser(agent)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{t: t, st: st, r: r, root: filepath.Join(t.TempDir(), "projects"), start: time.Now().Add(-time.Minute)}
	if err := os.MkdirAll(filepath.Join(g.root, "shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	g.restart()
	t.Cleanup(func() {
		g.rd.Close()
		_ = r.Close()
		_ = st.Close()
	})
	return g
}

// restart is a gateway that stopped and started: nothing is left in memory.
func (g *rig) restart() {
	if g.rd != nil {
		g.rd.Close()
	}
	rec, wait := g.rec, max(g.wait, 400*time.Millisecond)
	var st sessionfile.Store = g.st
	if g.broken != nil {
		st = g.broken
	}
	g.rd = sessionfile.New(sessionfile.Config{Store: st, Format: countedFormat{n: &g.parsers}, Roots: []string{g.root},
		Parsers: func(string) core.Parser { return anthropic.Adapter{}.Parser() }, Log: zap.NewNop(), Recording: func() sessionfile.Recording { return rec },
		Wait: wait, First: 10 * time.Millisecond, Quiet: 50 * time.Millisecond, Watch: time.Second})
}

func (g *rig) path(session string) string { return filepath.Join(g.root, "shop", session+".jsonl") }

func (g *rig) write(path string, b []byte) {
	g.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		g.t.Fatal(err)
	}
	// In one step: a client adds to its file, it never leaves it empty for a moment.
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		g.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		g.t.Fatal(err)
	}
}

func ident(session string) store.SessionIdent {
	return store.SessionIdent{Principal: core.PrincipalLocal, Client: client, Key: session}
}

// hook stores an app hook event at a time and tells the reader of it.
func (g *rig) hook(session string, phase core.HarnessPhase, at time.Time, files core.HarnessFiles) {
	g.t.Helper()
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: client, Seq: at.UnixNano(), ReceivedAt: at, Payload: []byte(`{}`),
		Event: core.HarnessEvent{Phase: phase, SessionKey: session}, Source: core.SourceApp}
	if err := g.st.SaveHook(g.t.Context(), rec); err != nil {
		g.t.Fatal(err)
	}
	g.rd.Notify(sessionfile.Event{Session: ident(session), Phase: phase, Files: files})
}

// stop is a turn's end with the reply it had.
func (g *rig) stop(session, reply string) {
	g.t.Helper()
	g.hook(session, core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path(session), Reply: reply})
	g.settle()
}

func (g *rig) settle() {
	g.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !g.rd.Idle(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			g.t.Fatal("the reader does not come to rest")
		}
	}
}

func (g *rig) calls(session string) []store.ExchangeRow {
	g.t.Helper()
	exs, err := g.r.SessionExchanges(core.PrincipalLocal, client, session)
	if err != nil {
		g.t.Fatal(err)
	}
	return exs
}

func (g *rig) want(session string, n int) []store.ExchangeRow {
	g.t.Helper()
	exs := g.calls(session)
	if len(exs) != n {
		g.t.Fatalf("session %s has %d calls, want %d", session, len(exs), n)
	}
	return exs
}

// byAgent counts a session's calls by the agent that made them.
func (g *rig) byAgent(session string) map[string]int {
	g.t.Helper()
	by := map[string]int{}
	for _, ex := range g.calls(session) {
		by[ex.CallerAgent]++
	}
	return by
}

// until waits for a session to have n calls, before the reader comes to rest.
func (g *rig) until(session string, n int) {
	g.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); len(g.calls(session)) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			g.want(session, n)
		}
	}
}

func (g *rig) sub(session, agent string) string {
	return filepath.Join(g.root, "shop", session, "subagents", "agent-"+agent+".jsonl")
}

func (g *rig) source(session string) store.SessionSource {
	g.t.Helper()
	s, ok, err := g.r.WithContext(g.t.Context()).SessionSource(ident(session))
	if err != nil || !ok {
		g.t.Fatalf("source of %s: %v, %v", session, ok, err)
	}
	return s
}

func (g *rig) file(session string) *appsession.File {
	return appsession.New(session, "", g.start)
}

func say(f *appsession.File, id, prompt, reply string) {
	f.Prompt(prompt)
	f.Call(appsession.Call{ID: id, Text: reply, Usage: appsession.Usage{Input: 10, Output: 20}})
}

// AC8, AC9, AC17: a turn's calls are stored once, with what the file does not say left unknown.
func TestReader_StoresATurn(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	f.Prompt("Run it")
	f.Call(appsession.Call{ID: "m1", Thinking: "Hm.", Tools: []appsession.Tool{{ID: "tu1", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}},
		Usage: appsession.Usage{Input: 3, Output: 40}})
	f.Call(appsession.Call{ID: "m2", Text: "Done.", Usage: appsession.Usage{Input: 5, Output: 6}})
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Done.")
	for _, ex := range g.want("s1", 2) {
		if ex.Origin != "session_file" || ex.Status != 0 || ex.TTFBNS != nil || len(ex.RequestHeaders)+len(ex.ResponseHeaders) != 0 ||
			ex.Method != "" || ex.Path != "" || ex.Parse != "ok" || ex.RequestBody == "" || ex.RequestMissing != "" {
			t.Errorf("row = %+v", ex)
		}
	}
	if s := g.source("s1"); s.ReadState != store.ReadOK || s.ClientVersion != appsession.Version {
		t.Errorf("source = %+v", s)
	}
	g.stop("s1", "Done.") // the same again
	g.want("s1", 2)
}

// AC9, AC10: the file lags behind the hook. The call is taken when its line comes, and a last
// line that is not finished waits.
func TestReader_LateAndHalfWrittenLines(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "Hello", "Hi.")
	whole := f.Bytes()
	g.write(g.path("s1"), whole[:len(whole)-40])
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Reply: "Hi."})
	time.Sleep(60 * time.Millisecond)
	if n := len(g.calls("s1")); n != 0 {
		t.Fatalf("%d calls before the line was whole", n)
	}
	g.write(g.path("s1"), whole)
	g.settle()
	g.want("s1", 1)

	// The reply never comes while the turn is waited for; the next read finds it.
	say(f, "m2", "And?", "Later.")
	g.stop("s1", "Later.")
	g.want("s1", 1)
	g.write(g.path("s1"), f.Bytes())
	g.hook("s1", core.PhaseSessionEnd, g.start, core.HarnessFiles{Session: g.path("s1")})
	g.settle()
	g.want("s1", 2)
}

// A reply with the same text as the one before it is not taken for it.
func TestReader_SameReplyTwice(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "Done.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Done.")
	say(f, "m2", "Two", "Done.")
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Reply: "Done."})
	time.Sleep(60 * time.Millisecond)
	g.write(g.path("s1"), f.Bytes())
	g.settle()
	g.want("s1", 2)
}

// AC9: a restart goes on from the stored place, also in the middle of a reply, and a request
// that needs older lines still finds them.
func TestReader_RestartInTheMiddle(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "First.")
	f.Prompt("Two")
	f.Call(appsession.Call{ID: "m2", Thinking: "Hm.", Text: "Second."})
	whole := f.Bytes()
	cut := bytes.Index(whole, []byte(`"Second."`))
	cut = bytes.LastIndexByte(whole[:cut], '\n') + 1 // m2 has its first line only
	g.write(g.path("s1"), whole[:cut])
	g.hook("s1", core.PhasePostTool, g.start, core.HarnessFiles{Session: g.path("s1")})
	g.settle()
	g.want("s1", 1)
	g.restart()
	g.write(g.path("s1"), whole)
	g.stop("s1", "Second.")
	exs := g.want("s1", 2)
	body, err := g.r.Content(exs[1].RequestBody)
	if err != nil || !strings.Contains(string(body), "First.") {
		t.Errorf("request after the restart = %.300s, %v", body, err)
	}
	reply, err := g.r.Content(exs[1].ResponseBody)
	if err != nil || !strings.Contains(string(reply), "Hm.") || !strings.Contains(string(reply), "Second.") {
		t.Errorf("reply after the restart = %s, %v", reply, err)
	}
}

// AC9: a file that moved goes on, and one that was replaced or cut is read from its start,
// without doubles.
func TestReader_MovedReplacedAndShortened(t *testing.T) {
	for _, restart := range []bool{false, true} {
		g := newRig(t)
		f := g.file("s1")
		say(f, "m1", "One", "First.")
		say(f, "m2", "Two", "Second.")
		g.write(g.path("s1"), f.Bytes())
		g.stop("s1", "Second.")
		g.want("s1", 2)
		if restart {
			g.restart()
		}

		moved := filepath.Join(g.root, "elsewhere", "s1.jsonl")
		say(f, "m3", "Three", "Third.")
		g.write(moved, f.Bytes())
		if err := os.Remove(g.path("s1")); err != nil {
			t.Fatal(err)
		}
		g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: moved, Reply: "Third."})
		g.settle()
		g.want("s1", 3)
		if restart {
			g.restart()
		}

		short := g.file("s1")
		say(short, "m2", "Two", "Second.")
		say(short, "m4", "Four", "Fourth.")
		g.write(moved, short.Bytes())
		g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: moved, Reply: "Fourth."})
		g.settle()
		g.want("s1", 4)
	}
}

// E4: two sessions at once keep their own calls, and a call that is in both files, as a copied
// session has it, is stored once.
func TestReader_TwoSessions(t *testing.T) {
	g := newRig(t)
	a, b := g.file("a"), g.file("b")
	say(a, "m1", "One", "From a.")
	say(b, "m1", "One", "From a.")
	say(b, "m2", "Two", "From b.")
	g.write(g.path("a"), a.Bytes())
	g.write(g.path("b"), b.Bytes())
	g.stop("a", "From a.")
	g.stop("b", "From b.")
	g.want("a", 1)
	g.want("b", 1)
}

// AC9: a call the proxy stored is not stored again from the file.
func TestReader_ProxiedCallIsNotDoubled(t *testing.T) {
	g := newRig(t)
	res := []byte(`{"id":"m1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"Hi."}],"usage":{"input_tokens":1,"output_tokens":2}}`)
	req := []byte(`{"model":"m","messages":[{"role":"user","content":"Hello"}]}`)
	ex := &core.Exchange{RequestID: "P1", PrincipalID: core.PrincipalLocal, Protocol: "anthropic", Client: client, SessionKey: "s1",
		Method: "POST", Path: "/v1/messages", Status: 200, Start: g.start, End: g.start.Add(time.Second),
		Request: core.Body{Chunks: [][]byte{req}, Size: int64(len(req))}, Response: core.Body{Chunks: [][]byte{res}, Size: int64(len(res))}}
	if err := g.st.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	p := anthropic.Adapter{}.Parser()
	out := p.Parse(core.ParseInput{Method: "POST", Path: "/v1/messages", Status: 200, RequestBody: req, ResponseBody: res, DecodeLimit: 1 << 20})
	evs, contents, err := core.Canonicalize(out.Events, p.HashExcludedFields())
	if err != nil {
		t.Fatal(err)
	}
	if err := g.st.SaveParse(t.Context(), "P1", core.PrincipalLocal, out.Status, evs, contents); err != nil {
		t.Fatal(err)
	}
	f := g.file("s1")
	say(f, "m1", "Hello", "Hi.")
	say(f, "m2", "More", "Yes.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Yes.")
	if exs := g.want("s1", 2); exs[0].Origin != "proxy" || exs[1].Origin != "session_file" {
		t.Errorf("origins = %s, %s", exs[0].Origin, exs[1].Origin)
	}
}

// AC12: what a cleanup removed does not come back, not even when a later request is put
// together from its lines, after a restart or in a session the store had only from the proxy.
func TestReader_CleanupStaysClean(t *testing.T) {
	g := newRig(t)
	g.start = time.Now().Add(-10 * 24 * time.Hour)
	f := g.file("s1")
	say(f, "m1", "Old prompt", "Old reply.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Old reply.")
	g.want("s1", 1)
	if _, err := g.st.Prune(t.Context(), time.Now().Add(-5*24*time.Hour), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	g.want("s1", 0)
	g.restart()
	g.start = time.Now().Add(-time.Minute)
	f.At = g.start
	say(f, "m2", "New prompt", "New reply.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "New reply.")
	exs := g.want("s1", 1)
	if body, err := g.r.Content(exs[0].RequestBody); err != nil || !strings.Contains(string(body), "Old prompt") {
		t.Errorf("the new request lacks the old lines: %.200s, %v", body, err)
	}

	// Never seen in the app before the cleanup.
	old := appsession.New("s2", "", time.Now().Add(-9*24*time.Hour))
	say(old, "x1", "Before", "Removed.")
	old.At = g.start
	say(old, "x2", "After", "Kept.")
	g.write(g.path("s2"), old.Bytes())
	g.stop("s2", "Kept.")
	g.want("s2", 1)
}

// D7: calls from before app recording was turned on are not taken; calls made while the
// gateway was stopped are (E3).
func TestReader_FromTheFirstHookOn(t *testing.T) {
	g := newRig(t)
	f := appsession.New("s1", "", g.start.Add(-time.Hour))
	say(f, "m1", "Before", "Too early.")
	f.At = g.start.Add(time.Second)
	say(f, "m2", "After", "Right.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Right.")
	g.want("s1", 1)

	b := g.file("s2") // begun after s1's first hook, while the gateway was stopped
	say(b, "n1", "One", "Unseen.")
	say(b, "n2", "Two", "Seen.")
	g.write(g.path("s2"), b.Bytes())
	g.hook("s2", core.PhaseTurnEnd, g.start.Add(30*time.Second), core.HarnessFiles{Session: g.path("s2"), Reply: "Seen."})
	g.settle()
	g.want("s2", 2)
}

// AC13: a subagent's file is tied to it, by its own event or, when that was missed, by the
// turn's end.
func TestReader_Subagents(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "Go", "Done.")
	g.write(g.path("s1"), f.Bytes())
	for _, agent := range []string{"a1", "a2"} {
		s := appsession.New("s1", agent, g.start)
		say(s, "sub-"+agent, "Look around", "Found "+agent+".")
		g.write(filepath.Join(g.root, "shop", "s1", "subagents", "agent-"+agent+".jsonl"), s.Bytes())
	}
	g.hook("s1", core.PhaseAgentEnd, g.start, core.HarnessFiles{Session: g.path("s1"), AgentID: "a1", Reply: "Found a1.",
		Agent: filepath.Join(g.root, "shop", "s1", "subagents", "agent-a1.jsonl")})
	g.settle()
	if n := g.byAgent("s1")["a1"]; n != 1 {
		t.Errorf("%d calls of a1 after its own event", n)
	}
	g.stop("s1", "Done.")
	g.hook("s1", core.PhaseSessionEnd, g.start, core.HarnessFiles{Session: g.path("s1")})
	g.settle()
	g.want("s1", 3)
	by := g.byAgent("s1")
	if by[""] != 1 || by["a1"] != 1 || by["a2"] != 1 {
		t.Errorf("calls by agent = %v", by)
	}
}

// AC14: a path from a hook opens nothing but a regular file of that session below the root.
func TestReader_RefusesPaths(t *testing.T) {
	g := newRig(t)
	outside := t.TempDir()
	mine := func(session string) []byte {
		f := g.file(session)
		say(f, "m-"+session, "Hello", "Hi.")
		return f.Bytes()
	}
	link := func(to, at string) {
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	g.write(filepath.Join(outside, "out.jsonl"), mine("out"))
	g.write(filepath.Join(outside, "link.jsonl"), mine("link"))
	link(filepath.Join(outside, "link.jsonl"), g.path("link"))
	g.write(filepath.Join(outside, "dir", "dir.jsonl"), mine("dir"))
	link(filepath.Join(outside, "dir"), filepath.Join(g.root, "linked"))
	g.write(g.path("other"), mine("other"))
	if err := os.Mkdir(g.path("folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(g.path("pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for session, path := range map[string]string{
		"out":      filepath.Join(outside, "out.jsonl"),
		"link":     g.path("link"),
		"dir":      filepath.Join(g.root, "linked", "dir.jsonl"),
		"dots":     filepath.Join(g.root, "..", "..", filepath.Base(outside), "out.jsonl"),
		"stranger": g.path("other"),
		"folder":   g.path("folder"),
		"pipe":     g.path("pipe"),
		"relative": "shop/relative.jsonl",
	} {
		g.hook(session, core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: path, Reply: "Hi."})
		g.settle()
		g.want(session, 0)
		if s := g.source(session); s.ReadState == store.ReadOK {
			t.Errorf("%s was read", session)
		}
	}
	// A config folder that is itself a symlink is the user's own way to keep it.
	real := g.root
	g.root = filepath.Join(t.TempDir(), "linked-root")
	link(real, g.root)
	g.restart()
	g.write(g.path("fine"), mine("fine"))
	g.stop("fine", "Hi.")
	g.want("fine", 1)
}

// AC15: lines that are not understood give no call, and the session says so; the next version
// that is understood clears nothing it should not.
func TestReader_UnknownFormat(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	f.Version = "9.9.9"
	say(f, "m1", "Hello", "Hi.")
	g.write(g.path("s1"), bytes.ReplaceAll(f.Bytes(), []byte(`"usage"`), []byte(`"spent"`)))
	g.stop("s1", "Hi.")
	g.want("s1", 0)
	if s := g.source("s1"); s.ReadState != store.ReadUnknown || s.ClientVersion != "9.9.9" {
		t.Errorf("source = %+v", s)
	}
	// Every line type has another name.
	g.write(g.path("s2"), bytes.ReplaceAll(f.Bytes(), []byte(`"type":"assistant"`), []byte(`"type":"reply"`)))
	g.stop("s2", "Hi.")
	if s := g.source("s2"); s.ReadState != store.ReadUnknown {
		t.Errorf("source of the renamed one = %+v", s)
	}
}

// A line over the limit is passed over: the call that needs it has no request.
func TestReader_LongLine(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 33 MiB")
	}
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", strings.Repeat("x", 33<<20), "Hi.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Hi.")
	if exs := g.want("s1", 1); exs[0].RequestBody != "" || exs[0].RequestMissing == "" {
		t.Errorf("row = %+v", exs[0])
	}
}

// Close returns while a turn is still waited for.
func TestReader_CloseWhileWaiting(t *testing.T) {
	g := newRig(t)
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Reply: "Never."})
	done := make(chan struct{})
	go func() { g.rd.Close(); close(done) }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("Close hangs")
	}
}

// A Stop that is read late ends only its own turn: the next reply, half written by then, is
// taken once it is whole.
func TestReader_LateStopLeavesTheNextReplyOpen(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "First.")
	f.Prompt("Two")
	ref := f.Request(false)
	before := len(f.Bytes())
	f.Reply(appsession.Call{ID: "m2", Thinking: "Hm.", Text: "Second.", Usage: appsession.Usage{Input: 1, Output: 1}}, ref)
	all := f.Bytes()
	half := before + bytes.IndexByte(all[before:], '\n') + 1
	g.write(g.path("s1"), all[:half])
	g.stop("s1", "First.")
	g.want("s1", 1)
	g.write(g.path("s1"), all)
	g.stop("s1", "Second.")
	exs := g.want("s1", 2)
	if body, err := g.r.Content(exs[1].ResponseBody); err != nil || !strings.Contains(string(body), "Second.") {
		t.Errorf("second reply = %s, %v", body, err)
	}
}

// The turn's reply is late and has the text of the turn before, with a tool call in between.
func TestReader_SameReplyAfterATool(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "Done.")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Done.")
	f.Prompt("Two")
	f.Call(appsession.Call{ID: "m2", Tools: []appsession.Tool{{ID: "t1", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}}})
	g.write(g.path("s1"), f.Bytes())
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Reply: "Done."})
	time.Sleep(60 * time.Millisecond)
	f.Call(appsession.Call{ID: "m3", Text: "Done."})
	g.write(g.path("s1"), f.Bytes())
	g.settle()
	g.want("s1", 3)
}

// AC15: "not understood" outlives a restart and a good read of another file of the session, and
// ends once the call can be read.
func TestReader_UnknownStays(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "First.")
	say(f, "m2", "Two", "Second.")
	good := f.Bytes()
	at := bytes.LastIndex(good, []byte(`"usage"`))
	bad := bytes.Clone(good)
	copy(bad[at:], `"spent"`)
	g.write(g.path("s1"), bad)
	g.stop("s1", "Second.")
	g.want("s1", 1)
	state := func(step, want string) {
		t.Helper()
		if s := g.source("s1"); s.ReadState != want {
			t.Errorf("%s: state %q, want %q", step, s.ReadState, want)
		}
	}
	state("one call not understood", store.ReadUnknown)

	sub := filepath.Join(g.root, "shop", "s1", "subagents", "agent-a1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o700); err != nil {
		t.Fatal(err)
	}
	a := appsession.New("s1", "a1", g.start)
	say(a, "x1", "Look", "Found.")
	g.write(sub, a.Bytes())
	g.hook("s1", core.PhaseAgentEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Agent: sub, AgentID: "a1", Reply: "Found."})
	g.settle()
	g.want("s1", 2)
	state("a good subagent", store.ReadUnknown)

	g.restart()
	say(f, "m3", "Three", "Third.")
	more := append(bytes.Clone(bad), f.Bytes()[len(good):]...)
	g.write(g.path("s1"), more)
	g.stop("s1", "Third.")
	g.want("s1", 3)
	state("after a restart", store.ReadUnknown)

	g.restart() // as a version that can read the line
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "Third.")
	g.want("s1", 4)
	state("once it is understood", store.ReadOK)
}

// A file that is only late, or has a line cut short by a crash, is not one of an unknown format.
func TestReader_LateOrTornIsNotUnknown(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	f.Prompt("One")
	g.write(g.path("s1"), f.Bytes())
	g.stop("s1", "First.")
	f.Raw("{\"type\":\"user\",\"mess\n")
	f.Call(appsession.Call{ID: "m1", Text: "First."})
	say(f, "m2", "Two", "Second.")
	g.write(g.path("s1"), f.Bytes())
	g.hook("s1", core.PhasePostTool, g.start, core.HarnessFiles{Session: g.path("s1")})
	g.settle()
	g.want("s1", 2)
	if s := g.source("s1"); s.ReadState != store.ReadOK {
		t.Errorf("state = %q", s.ReadState)
	}
}

// brokenStore fails its first saves.
type brokenStore struct {
	*store.Store
	fails atomic.Int32
	saves atomic.Int32
}

func (b *brokenStore) SaveFileRead(ctx context.Context, r store.FileRead) ([]string, error) {
	b.saves.Add(1)
	if b.fails.Add(-1) >= 0 {
		return nil, errors.New("disk full")
	}
	return b.Store.SaveFileRead(ctx, r)
}

// A read the store did not take is made again after a wait, and not for ever.
func TestReader_StoreFails(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "One", "First.")
	g.write(g.path("s1"), f.Bytes())
	for _, c := range []struct{ fails, calls int }{{1 << 30, 0}, {2, 1}} {
		b := &brokenStore{Store: g.st}
		b.fails.Store(int32(c.fails))
		g.rd.Close()
		g.rd = sessionfile.New(sessionfile.Config{Store: b, Format: claudecode.SessionFormat{}, Roots: []string{g.root},
			Parsers: func(string) core.Parser { return anthropic.Adapter{}.Parser() }, Log: zap.NewNop(),
			Wait: 400 * time.Millisecond, First: 10 * time.Millisecond, Quiet: 50 * time.Millisecond, Watch: time.Second})
		g.stop("s1", "First.")
		g.want("s1", c.calls)
		if n := b.saves.Load(); n < 2 || n > 12 {
			t.Errorf("%d saves after %d failures", n, c.fails)
		}
	}
}

// A small file cannot ask for a huge request.
func TestReader_HugeRequest(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	f.Prompt(strings.Repeat("x", 1<<20))
	f.Call(appsession.Call{ID: "m1", Text: "Hi."})
	lines := bytes.SplitAfter(f.Bytes(), []byte("\n"))
	for i, l := range lines {
		if !bytes.Contains(l, []byte(`"type":"api-request"`)) {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal(l, &v); err != nil {
			t.Fatal(err)
		}
		tail := v["tail"].([]any)
		for range 200 {
			tail = append(tail, tail[0])
		}
		v["tail"] = tail
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		lines[i] = append(b, '\n')
	}
	g.write(g.path("s1"), bytes.Join(lines, nil))
	g.stop("s1", "Hi.")
	if exs := g.want("s1", 1); exs[0].RequestBody != "" || exs[0].RequestMissing == "" {
		t.Errorf("row = %+v", exs[0])
	}
}
