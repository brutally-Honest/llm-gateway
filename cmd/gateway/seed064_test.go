package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// TestSeed064 is the seed for docs/manual-checks/064-account-labels.md. It is not a
// behaviour test. Run it with LLMGW_SEED_064 set to a directory that does not yet hold a
// gateway.db; it writes a fresh capture store there with made-up Claude Code sessions of
// the last days: three with hooks from <home>/.claude (one of them billed to two
// organisations), two from <home>/.claude-personal and two with no hooks. <home> is
// LLMGW_SEED_HOME, /home/demo when unset. Without LLMGW_SEED_064 it skips.
func TestSeed064(t *testing.T) {
	dir := os.Getenv("LLMGW_SEED_064")
	if dir == "" {
		t.Skip("LLMGW_SEED_064 is not set; this is the manual-check seed, not a behaviour test")
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err == nil {
		t.Fatalf("%s already holds a %s; give a fresh directory", dir, store.DBName)
	}
	home := os.Getenv("LLMGW_SEED_HOME")
	if home == "" {
		home = "/home/demo"
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	// Made at run time, the same on every run: one organisation per account.
	r := rand.New(rand.NewPCG(64, 64))
	org := func() string {
		a, b := r.Uint64(), r.Uint64()
		return fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", a>>32, a>>16&0xffff, a&0xfff, b>>52, b&0xffffffffffff)
	}
	work, personal, side := org(), org(), org()

	now := time.Now()
	var seq int64
	for _, ses := range []struct {
		key, folder, project, prompt string
		age                          time.Duration
		orgs                         []string
	}{
		{"s064-work-1", ".claude", "shop-api", "Add paging to the orders endpoint.", 3 * time.Hour, []string{work}},
		{"s064-home-1", ".claude-personal", "dotfiles", "Tidy up my shell aliases.", 8 * time.Hour, []string{personal}},
		{"s064-work-2", ".claude", "shop-api", "Why does the checkout test flake?", 26 * time.Hour, []string{work}},
		{"s064-bare-1", "", "", "Explain this stack trace.", 30 * time.Hour, []string{work}},
		{"s064-home-2", ".claude-personal", "recipe-box", "Sort the recipes by cooking time.", 50 * time.Hour, []string{personal}},
		{"s064-work-3", ".claude", "billing", "Move the invoice job to the side account.", 72 * time.Hour, []string{work, side}},
		{"s064-bare-2", "", "", "Write a commit message for this diff.", 96 * time.Hour, []string{personal}},
	} {
		start := now.Add(-ses.age)
		for n, id := range ses.orgs {
			seed064Call(t, s, ses.key, n+1, start.Add(time.Duration(n)*time.Minute), ses.prompt, "Done.", id)
		}
		if ses.folder == "" {
			continue // hooks off: the account is unknown
		}
		seq++
		seed064Hook(t, s, seq, ses.key, start, filepath.Join(home, ses.project),
			filepath.Join(home, ses.folder, "projects", ses.project, ses.key+".jsonl"), ses.prompt)
	}
	t.Logf("seeded %s: 3 sessions from %s/.claude, 2 from %s/.claude-personal, 2 with no hooks", dir, home, home)
}

// seed064Call stores one exchange whose response names the organisation billed.
func seed064Call(t *testing.T, s *store.Store, key string, n int, start time.Time, prompt, reply, org string) {
	t.Helper()
	id := fmt.Sprintf("%s-%02d", key, n)
	ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
		Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
		ResponseHeader: http.Header{"Anthropic-Organization-Id": {org}},
		SessionKey:     key, Start: start, End: start.Add(2 * time.Second)}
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

// seed064Hook stores a session's prompt event, with the transcript path that names its
// Claude config folder.
func seed064Hook(t *testing.T, s *store.Store, seq int64, key string, at time.Time, workDir, transcript, prompt string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"hook_event_name": string(core.PhasePrompt), "session_id": key,
		"cwd": workDir, "transcript_path": transcript, "prompt": prompt})
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "claude-code", Seq: seq,
		ReceivedAt: at, Payload: payload,
		Event: core.HarnessEvent{Phase: core.PhasePrompt, SessionKey: key, WorkDir: workDir}}
	if err := s.SaveHook(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}
