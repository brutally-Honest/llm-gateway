package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// goldenDir holds the JSON export of every session fixture, as main at c05e4b7 writes it.
const goldenDir = "testdata/export_v1"

// goldenSessions is the shared session fixtures, then the manual-check seeds of specs 060,
// 063 and 064 at a fixed time. Sessions that tests build inline for one assertion are not
// among them, nor is the seed of spec 061, which repeats plain prompts at scale.
func goldenSessions() []sessionfixtures.Fixture {
	ago := func(d time.Duration) time.Time { return sessionfixtures.Start.Add(-d) }
	id := func(key string) string { return sessionURLID("local", "claude-code", key) }
	seeds := func(key string) func(testing.TB, *store.Store) string {
		return func(tb testing.TB, s *store.Store) string {
			seedSession060(tb.(*testing.T), s, ago)
			return id(key)
		}
	}
	return append(sessionfixtures.All(),
		sessionfixtures.Fixture{Name: "seed060_normal", Fill: seeds("s060-normal")},
		sessionfixtures.Fixture{Name: "seed060_hostile", Fill: seeds(`../../etc/passwd"; x=.md`)},
		sessionfixtures.Fixture{Name: "seed060_big", Fill: seeds("s060-big")},
		sessionfixtures.Fixture{Name: "seed063_secrets", Fill: func(tb testing.TB, s *store.Store) string {
			var seq int64
			a := &seed063Session{t: tb.(*testing.T), s: s, seq: &seq, key: "s063-secrets", at: ago(3 * time.Hour)}
			a.turn("Start the server with the local settings.", "The settings are loaded.",
				seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/.env"}, result: "PORT=8080\n"})
			a.turn("Print the settings with a command.", "The sandbox did not let the command open the file.",
				seed063Tool{name: "Bash", input: map[string]string{"command": "cat .env"}, result: "Exit code 1", failed: true})
			return id(a.key)
		}},
		sessionfixtures.Fixture{Name: "seed064_two_orgs", Fill: func(tb testing.TB, s *store.Store) string {
			t := tb.(*testing.T)
			const key = "s064-work-3"
			start := ago(72 * time.Hour)
			seed064Call(t, s, key, 1, start, "Move the invoice job.", "Done.", "00000000-0000-4000-8000-000000000001")
			seed064Call(t, s, key, 2, start.Add(time.Minute), "Move the invoice job.", "Done.", "00000000-0000-4000-8000-000000000002")
			seed064Hook(t, s, 1, key, start, sessionfixtures.Home+"/billing",
				sessionfixtures.Home+"/.claude/projects/billing/"+key+".jsonl", "Move the invoice job.")
			return id(key)
		}},
	)
}

// hashed are the sessions whose export is too big to keep: its sha256 is kept instead.
var hashed = map[string]bool{"seed060_big": true}

// 070 AC11: the JSON export stays version 1 and byte-identical to main, for every session
// fixture, one session and several, with and without diffs.
//
// The files of goldenDir were written by main's grouping. LLMGW_UPDATE_EXPORT_GOLDEN=1
// writes them again: do that only for a change of the JSON export that main makes too (a
// new price, a new field of version 1), never to make a change of grouping pass.
func TestExport_JSONVersion1IsByteIdentical(t *testing.T) {
	t.Setenv("HOME", sessionfixtures.Home)
	adapters, _ := registered()
	cfg, _, ok := loadConfig(zap.NewNop(), "", func(string) (string, bool) { return "", false }, adapters)
	if !ok {
		t.Fatal("no default config")
	}
	registerCostBooks()
	update := os.Getenv("LLMGW_UPDATE_EXPORT_GOLDEN") == "1"

	check := func(t *testing.T, fill []sessionfixtures.Fixture, name string) {
		t.Helper()
		dir := t.TempDir()
		s, err := store.Open(dir, zap.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(fill))
		for i, f := range fill {
			ids[i] = f.Fill(t, s)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := store.OpenReader(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		for _, diffs := range []bool{false, true} {
			opts := export.Options{Format: export.FormatJSON, Diffs: diffs}
			var file ui.ExportFile
			if len(ids) == 1 {
				file, err = ui.Export(t.Context(), r, viewSettings(cfg), ids[0], opts)
			} else {
				file, err = ui.ExportMany(t.Context(), r, viewSettings(cfg), ids, opts)
			}
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(goldenDir, name+".json")
			if diffs {
				path = filepath.Join(goldenDir, name+".diffs.json")
			}
			body := file.Body
			if hashed[name] {
				sum := sha256.Sum256(body)
				body, path = []byte(hex.EncodeToString(sum[:])+"\n"), path+".sha256"
			}
			if update {
				if err := os.MkdirAll(goldenDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, body, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(body, want) {
				t.Errorf("%s: the export differs from main's: %s", path, firstDifference(string(body), string(want)))
			}
		}
	}

	all := goldenSessions()
	for _, f := range all {
		t.Run(f.Name, func(t *testing.T) { check(t, []sessionfixtures.Fixture{f}, f.Name) })
	}
	t.Run("several", func(t *testing.T) {
		var several []sessionfixtures.Fixture
		for _, f := range all {
			switch f.Name {
			case "parallel_subagents", "bang_commands", "four_rows", "seed060_normal":
				several = append(several, f)
			}
		}
		check(t, several, "several")
	})
}

// firstDifference names the first line two documents differ in.
func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b || (i < len(g)) != (i < len(w)) {
			return fmt.Sprintf("line %d is %q, want %q", i+1, a, b)
		}
	}
	return "the same lines"
}
