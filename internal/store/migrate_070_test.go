package store_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 070 AC18: a store written before migration 8 keeps its hook events, whose run time is
// unknown, and new hook events carry the time their hook says. Until the gateway has upgraded
// the store a reader refuses it with ErrOldSchema.
func TestOpen_MigratesStoreFromVersion7AddingToolRunTime(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 7; n++ {
		if _, err := old.Exec(store.MigrationForTest(n)); err != nil {
			t.Fatalf("migration %d: %v", n, err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 7`,
		`INSERT INTO content (hash, size, location, data) VALUES ('h', 2, 'inline', '{}')`,
		`INSERT INTO hook_events (seq, principal_id, client, session_key, tool_use_id, phase, source_name,
			tool_name, agent_id, agent_type, payload_hash, received_at)
			VALUES (1, 'local', 'cc', 'k', 'old', 'post_tool', 'P', 'Bash', '', '', 'h', 5)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenReader(dir); err == nil || !strings.Contains(err.Error(), "schema older than gateway (database version 7") {
		t.Fatalf("OpenReader before the upgrade = %v, want the old schema refused", err)
	}

	s, _ := open(t, dir)
	for _, c := range []struct {
		tool string
		took *time.Duration
	}{{"timed", new(1500 * time.Millisecond)}, {"zero", new(time.Duration(0))}, {"untimed", nil}} {
		ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: "k", ToolCallID: c.tool, ToolName: "Bash", Duration: c.took}
		rec := hookRec(`{}`, ev, time.Unix(10, 0))
		rec.PrincipalID, rec.Client = "local", "cc"
		if err := s.SaveHook(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	rows, err := r.HookEvents("local", "cc", "k")
	if err != nil || len(rows) != 4 {
		t.Fatalf("hook events = %d, %v; want the old one and three new", len(rows), err)
	}
	want := map[string]*int64{"old": nil, "timed": new(int64(1500)), "zero": new(int64(0)), "untimed": nil}
	for _, h := range rows {
		w := want[h.ToolUseID]
		if (h.DurationMS == nil) != (w == nil) || (w != nil && *h.DurationMS != *w) {
			t.Errorf("%s: duration = %v, want %v", h.ToolUseID, h.DurationMS, w)
		}
	}
}

// 070 AC20: a file's history is read through its own index, not by walking every effect.
func TestMigrate_FileChangesIndexServesOnePath(t *testing.T) {
	dir := t.TempDir()
	open(t, dir)
	var plan string
	var a, b, c int
	if err := rawDB(t, dir).QueryRow(`EXPLAIN QUERY PLAN SELECT id FROM effects
		WHERE kind = 'file_change' AND root = '/w' AND path = '/w/a' ORDER BY at DESC`).Scan(&a, &b, &c, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "effects_file_changes") {
		t.Errorf("plan = %q, want the file change index", plan)
	}
}
