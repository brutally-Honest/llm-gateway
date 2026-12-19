package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// TestSeed060 is the seed for docs/manual-checks/060-export-and-noise.md. It is not a
// behaviour test. Run it with LLMGW_SEED_060 set to a directory that does not yet hold a
// gateway.db; it writes a fresh capture store there with made-up data: three Claude Code
// sessions (a normal one, one full of hostile text, one with a diff over 2,000 lines),
// 10,000 unassigned connections and three unassigned file effects. Everything is dated in
// the last hour before the run, so the UI shows it as recent. Without the variable it skips.
func TestSeed060(t *testing.T) {
	dir := os.Getenv("LLMGW_SEED_060")
	if dir == "" {
		t.Skip("LLMGW_SEED_060 is not set; this is the manual-check seed, not a behaviour test")
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err == nil {
		t.Fatalf("%s already holds a %s; give a fresh directory", dir, store.DBName)
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }

	seedSession060(t, s, ago)
	seedUnassigned060(t, s, ago)
	t.Logf("seeded %s: sessions claude-code/s060-normal, claude-code/s060-hostile, "+
		"claude-code/s060-big; 10,000 unassigned connections; 3 unassigned file effects", dir)
}

// seed060Call stores one exchange of a session: a prompt and a reply, with usage.
func seed060Call(t *testing.T, s *store.Store, key string, n int, start time.Time, prompt, reply string) {
	t.Helper()
	id := fmt.Sprintf("%s-%02d", key, n)
	ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
		Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
		SessionKey: key, Start: start, End: start.Add(2 * time.Second)}
	if err := s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	evs := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"claude-sonnet-5"}`)}}
	var contents []core.Content
	for _, m := range []struct{ role, text string }{{"user", prompt}, {"assistant", reply}} {
		raw, _ := json.Marshal(map[string]string{"type": "text", "text": m.text})
		bh, mh := store.ContentHash(raw), store.ContentHash([]byte(m.text))
		contents = append(contents, core.Content{Hash: bh, Bytes: raw}, core.Content{Hash: mh, Bytes: []byte(m.text)})
		p, _ := json.Marshal(map[string]any{"role": m.role, "blocks": []map[string]string{{"hash": bh, "type": "text"}}})
		evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindMessage, ContentHash: mh, Payload: p})
	}
	evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindUsage,
		Payload: []byte(`{"input_tokens":1200,"output_tokens":240,"cache_read_input_tokens":8000}`)})
	if err := s.SaveParse(t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		t.Fatal(err)
	}
}

// seed060Hook stores one harness event (a tool starting or ending) of a session.
func seed060Hook(t *testing.T, s *store.Store, seq int64, key string, at time.Time, phase core.HarnessPhase, tool, name, input string) {
	t.Helper()
	ev := core.HarnessEvent{Phase: phase, SessionKey: key, ToolCallID: tool, ToolName: name, WorkDir: "/work"}
	if input != "" {
		ev.ToolInput = []byte(input)
	}
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "claude-code", Seq: seq,
		ReceivedAt: at, Payload: []byte(fmt.Sprintf(`{"hook_event_name":%q,"seq":%d}`, string(phase), seq)), Event: ev}
	if err := s.SaveHook(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}

// seed060Changes stores one session's file effects and their copies in one checkpoint.
func seed060Changes(t *testing.T, s *store.Store, key string, effs []core.Effect, copies [][]byte) {
	t.Helper()
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "claude-code", Key: key}
	for i := range effs {
		effs[i].Principal, effs[i].Client, effs[i].SessionKey = id.Principal, id.Client, key
	}
	if err := s.SaveCheckpoint(t.Context(), id, store.Checkpoint{Effects: effs, Copies: copies}); err != nil {
		t.Fatal(err)
	}
}

// seed060Change builds a file-change effect; a nil after or before has no copy.
func seed060Change(path string, c core.FileChange, at time.Time, after, before []byte) core.Effect {
	ef := core.Effect{Kind: core.EffectFileChange, At: at, Root: filepath.Dir(filepath.Dir(path)),
		Path: path, Change: c, Mode: "git", Size: int64(len(after))}
	if after != nil {
		ef.AfterHash = store.ContentHash(after)
	}
	if before != nil {
		ef.BeforeHash = store.ContentHash(before)
	}
	return ef
}

// seedSession060 stores the three sessions and their file changes and hook events.
func seedSession060(t *testing.T, s *store.Store, ago func(time.Duration) time.Time) {
	var seq int64
	hook := func(key string, at time.Time, phase core.HarnessPhase, tool, name, input string) {
		seq++
		seed060Hook(t, s, seq, key, at, phase, tool, name, input)
	}

	// Session 1, "normal": a modified file with a real diff, a created file, a deleted file.
	const normal = "s060-normal"
	v1 := []byte("package greet\n\nfunc Hello(name string) string {\n\treturn \"hi \" + name\n}\n")
	v2 := []byte("package greet\n\n// Hello greets a person by name.\nfunc Hello(name string) string {\n\tif name == \"\" {\n\t\tname = \"world\"\n\t}\n\treturn \"hello, \" + name\n}\n")
	created := []byte("# Notes\n\nThe greeting now handles an empty name.\n")
	deleted := []byte("old scratch file\nnot needed any more\n")
	seed060Call(t, s, normal, 1, ago(50*time.Minute), "Refactor the greeting module.", "I will start with greet.go.")
	seed060Call(t, s, normal, 2, ago(40*time.Minute), "Handle an empty name too.", "Done. Hello now uses world for an empty name.")
	seed060Call(t, s, normal, 3, ago(30*time.Minute), "Write a short note about it.", "Added docs/notes.md.")
	hook(normal, ago(45*time.Minute), core.PhasePreTool, "n-t1", "Edit", `{"file_path":"/work/normal/src/greet.go"}`)
	hook(normal, ago(44*time.Minute), core.PhasePostTool, "n-t1", "Edit", `{"file_path":"/work/normal/src/greet.go"}`)
	hook(normal, ago(35*time.Minute), core.PhasePreTool, "n-t2", "Write", `{"file_path":"/work/normal/docs/notes.md"}`)
	hook(normal, ago(34*time.Minute), core.PhasePostTool, "n-t2", "Write", `{"file_path":"/work/normal/docs/notes.md"}`)
	seed060Changes(t, s, normal, []core.Effect{
		seed060Change("/work/normal/src/greet.go", core.FileModified, ago(44*time.Minute), v2, v1),
		seed060Change("/work/normal/docs/notes.md", core.FileCreated, ago(34*time.Minute), created, nil),
		seed060Change("/work/normal/old.txt", core.FileDeleted, ago(33*time.Minute), nil, deleted),
	}, [][]byte{v1, v2, created, deleted})

	// Session 2, "hostile": backtick fences, a heading, raw HTML, a javascript link, CRLF
	// and lone CR line breaks, a hostile session key, a binary file and a missing before copy.
	const hostile = `../../etc/passwd"; x=.md`
	hostilePrompt := "```\n# <img src=x onerror=alert(1)>\n[link](javascript:alert(1))\r\nCRLF line\rlone CR\n```"
	hostileReply := "Reply with `code` and a # heading line\r\n<script>alert(2)</script>\r```\r\nend"
	seed060Call(t, s, hostile, 1, ago(55*time.Minute), hostilePrompt, hostileReply)
	seed060Call(t, s, hostile, 2, ago(20*time.Minute), "# Second prompt\n```", "[ok](https://example.com)")
	hook(hostile, ago(54*time.Minute), core.PhasePreTool, "h-t1", "Write",
		`{"file_path":"/work/hostile/`+"```fence```"+`/<img src=x onerror=alert(1)>.md"}`)
	hook(hostile, ago(53*time.Minute), core.PhasePostTool, "h-t1", "Write",
		`{"file_path":"/work/hostile/`+"```fence```"+`/<img src=x onerror=alert(1)>.md"}`)
	hostileBefore := []byte("line one\r\n# heading\r\n```\r\nmixed\rlone CR here\n[link](javascript:alert(1))\n")
	hostileAfter := []byte("line one\r\n## heading changed\r\n```go\r\nmixed\rlone CR here\n[link](javascript:alert(1))\n")
	binBefore := []byte{0x00, 0x01, 0x02, 0x00, 0xff, 0x00, 'P', 'K'}
	binAfter := []byte{0x00, 0x02, 0x03, 0x00, 0xfe, 0x00, 'P', 'K', 0x00}
	missingBefore := []byte("after text, its before copy was never stored\n")
	seed060Changes(t, s, hostile, []core.Effect{
		seed060Change("/work/hostile/"+"```fence```"+"/# heading.md", core.FileModified, ago(54*time.Minute), hostileAfter, hostileBefore),
		seed060Change("/work/hostile/[link](javascript:alert(1)).txt", core.FileCreated, ago(50*time.Minute), hostileAfter, nil),
		seed060Change("/work/hostile/image.bin", core.FileModified, ago(40*time.Minute), binAfter, binBefore),
		// The store's foreign key on before_hash refuses a hash with no stored copy, so a
		// missing before copy is seeded as no before hash at all (see the report).
		seed060Change("/work/hostile/missing-before.txt", core.FileModified, ago(25*time.Minute), missingBefore, nil),
	}, [][]byte{hostileBefore, hostileAfter, binBefore, binAfter, missingBefore})

	// Session 3, "big": one file whose diff changes more than 2,000 lines.
	const big = "s060-big"
	var bigBefore, bigAfter strings.Builder
	for i := range 2500 {
		fmt.Fprintf(&bigBefore, "row %d: the original text of this line\n", i)
		fmt.Fprintf(&bigAfter, "row %d: rewritten text of this line\n", i)
	}
	bigB, bigA := []byte(bigBefore.String()), []byte(bigAfter.String())
	seed060Call(t, s, big, 1, ago(15*time.Minute), "Rewrite the whole table.", "Rewrote all 2,500 rows.")
	hook(big, ago(16*time.Minute), core.PhasePreTool, "b-t1", "Write", `{"file_path":"/work/big/table.txt"}`)
	hook(big, ago(15*time.Minute), core.PhasePostTool, "b-t1", "Write", `{"file_path":"/work/big/table.txt"}`)
	seed060Changes(t, s, big, []core.Effect{
		seed060Change("/work/big/table.txt", core.FileModified, ago(15*time.Minute), bigA, bigB),
	}, [][]byte{bigB, bigA})
}

// seedUnassigned060 stores 10,000 connections linked to no session and three unassigned
// file effects. Nine in ten go to the harness's own host; the rest go to a mix of other
// hosts, including hostile and very long ones.
func seedUnassigned060(t *testing.T, s *store.Store, ago func(time.Duration) time.Time) {
	type target struct {
		host string
		port int
	}
	others := []target{
		{"pypi.org", 443}, {"registry.npmjs.org", 443}, {"localhost", 5432}, {"github.com", 443},
		{"objects.githubusercontent.com", 443}, {"proxy.golang.org", 443}, {"sum.golang.org", 443},
		{"index.crates.io", 443}, {"static.rust-lang.org", 443}, {"deb.debian.org", 80},
		{"archive.ubuntu.com", 80}, {"files.pythonhosted.org", 443}, {"api.openai.com", 443},
		{"generativelanguage.googleapis.com", 443}, {"localhost", 6379}, {"localhost", 3000},
		{"127.0.0.1", 8080}, {"example.com", 443}, {"example.org", 80}, {"ifconfig.me", 443},
		{"telemetry.example.net", 443}, {"cdn.example.net", 8443}, {"ntp.ubuntu.com", 123},
		{"dns.google", 853}, {"fonts.gstatic.com", 443}, {"hooks.slack.com", 443},
		{"<b>evil</b>.example", 443}, {strings.Repeat("x", 200-len(".example")) + ".example", 443},
		{"logs.example.com", 4317}, {"[link](javascript:alert(1)).example", 443},
	}
	const total, batch = 10000, 500
	window := time.Hour - 2*time.Minute
	for start := 0; start < total; start += batch {
		effs := make([]core.Effect, 0, batch)
		for i := start; i < start+batch; i++ {
			tg := target{"api.anthropic.com", 443}
			if i%10 == 0 {
				tg = others[(i/10)%len(others)]
			}
			at := ago(window - time.Duration(i)*window/total)
			effs = append(effs, core.Effect{Kind: core.EffectNetConn, At: at, EndedAt: at.Add(1500 * time.Millisecond),
				Principal: core.PrincipalLocal, Client: "unknown", Host: tg.host, Port: tg.port, Via: "connect",
				Outcome: core.NetOK, BytesUp: int64(200 + i%900), BytesDown: int64(4000 + i%50000)})
		}
		if err := s.SaveEffects(t.Context(), effs, nil); err != nil {
			t.Fatal(err)
		}
	}

	// Three unassigned file effects: a created file, a modified file with copies, and a read.
	created := []byte("made outside any session\n")
	before := []byte("before, outside any session\n")
	after := []byte("after, outside any session\n")
	effs := []core.Effect{
		seed060Change("/work/unassigned/new.txt", core.FileCreated, ago(30*time.Minute), created, nil),
		seed060Change("/work/unassigned/edit.txt", core.FileModified, ago(20*time.Minute), after, before),
		{Kind: core.EffectFileRead, At: ago(10 * time.Minute), Client: "unknown", Path: "/work/unassigned/read.txt",
			Detail: "lines 1-20", Principal: core.PrincipalLocal},
	}
	for i := range effs {
		effs[i].Principal, effs[i].Client = core.PrincipalLocal, "unknown"
	}
	if err := s.SaveEffects(t.Context(), effs, [][]byte{created, before, after}); err != nil {
		t.Fatal(err)
	}
}
