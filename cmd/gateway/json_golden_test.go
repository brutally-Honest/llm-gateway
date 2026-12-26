package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// jsonGoldenDir holds the --json output of every read command, as main at 49f72e3 writes it.
const jsonGoldenDir = "testdata/json_v1"

// 073 AC27: the --json output of every command that reads the store is byte-identical to
// main's, on one store with six of the session fixtures. The JSON export has its own test,
// TestExport_JSONVersion1IsByteIdentical.
//
// LLMGW_UPDATE_JSON_GOLDEN=1 writes the files again: do that only for a change of the output
// that is meant, never to make a change of the web page pass.
func TestReadCommands_JSONIsByteIdentical(t *testing.T) {
	t.Setenv("HOME", sessionfixtures.Home)
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, f := range goldenSessions() {
		switch f.Name { // some fixtures share their exchange ids, so one store cannot hold them all
		case "parallel_subagents", "bang_commands", "four_rows", "seed060_normal", "seed063_secrets", "seed064_two_orgs":
			ids[f.Name] = f.Fill(t, s)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now := sessionfixtures.Start.Add(time.Hour)
	since := now.AddDate(0, 0, -30).Format(time.RFC3339)
	update := os.Getenv("LLMGW_UPDATE_JSON_GOLDEN") == "1"

	for name, args := range map[string][]string{
		"sessions":           {"sessions", "--since", since},
		"turns_subagents":    {"turns", ids["parallel_subagents"]},
		"turns_commands":     {"turns", ids["bang_commands"]},
		"agents":             {"agents", ids["parallel_subagents"]},
		"files":              {"files", "--since", since},
		"one_file":           {"files", sessionfixtures.Home + "/app/routes.md", "--since", since},
		"tools":              {"tools", "--since", since},
		"tools_of_a_session": {"tools", "--session", ids["parallel_subagents"]},
		"costs":              {"costs", "--since", since},
		"time":               {"time", "--since", since},
		"unknown_session":    {"turns", sessionURLID("local", "claude-code", "nope")},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errs bytes.Buffer
			run(t.Context(), deps{args: append(args, "--json"), stdout: &out, stderr: &errs, stdin: noRead{t},
				now: func() time.Time { return now },
				lookupEnv: func(k string) (string, bool) {
					if k == "GATEWAY_CAPTURE_DIR" {
						return dir, true
					}
					return "", false
				}})
			if out.Len() == 0 {
				t.Fatalf("no output: %s", errs.String())
			}
			path := filepath.Join(jsonGoldenDir, name+".json")
			if update {
				if err := os.MkdirAll(jsonGoldenDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), want) {
				t.Errorf("%s: the output differs from main's: %s", path, firstDifference(out.String(), string(want)))
			}
		})
	}
}
