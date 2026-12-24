package claudecode_test

import (
	"encoding/json"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
)

// AC1, E1: the config folder is what comes before the last "/projects/" of the hook's
// transcript_path.
func TestAccountFolder(t *testing.T) {
	for _, tc := range []struct{ name, transcript, want string }{
		{"default folder", "/home/u/.claude/projects/-home-u-app/s.jsonl", "/home/u/.claude"},
		{"custom folder", "/srv/cc/work/projects/-srv-app/s.jsonl", "/srv/cc/work"},
		{"project path holds projects", "/home/u/.claude/projects/-home-u-projects-app/s.jsonl", "/home/u/.claude"},
		{"E1 the last projects counts", "/home/u/projects/cc/projects/-app/s.jsonl", "/home/u/projects/cc"},
		{"unclean path", "/home/u//.claude/projects/p/s.jsonl", "/home/u/.claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(map[string]string{"transcript_path": tc.transcript, "cwd": "/w"})
			if err != nil {
				t.Fatal(err)
			}
			got, ok := claudecode.Profile{}.AccountFolder(payload)
			if !ok || got != tc.want {
				t.Errorf("AccountFolder(%s) = %q, %v; want %q", tc.transcript, got, ok, tc.want)
			}
		})
	}
}

// AC1, AC3: a payload that names no folder gives none.
func TestAccountFolder_None(t *testing.T) {
	for name, payload := range map[string]string{
		"missing":             `{"cwd":"/home/u/.claude/projects/p"}`,
		"empty":               `{"transcript_path":""}`,
		"relative":            `{"transcript_path":".claude/projects/p/s.jsonl"}`,
		"tilde":               `{"transcript_path":"~/.claude/projects/p/s.jsonl"}`,
		"no projects folder":  `{"transcript_path":"/home/u/.claude/s.jsonl"}`,
		"projects at the top": `{"transcript_path":"/projects/p/s.jsonl"}`,
		"part of a name":      `{"transcript_path":"/home/u/myprojects/p/s.jsonl"}`,
		"not a string":        `{"transcript_path":7}`,
		"broken json":         `{"transcript_path":"/home/u/.claude/projects/p/s.jsonl"`,
		"not an object":       `[1]`,
		"nothing":             ``,
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := (claudecode.Profile{}).AccountFolder([]byte(payload)); ok || got != "" {
				t.Errorf("AccountFolder(%s) = %q, %v; want none", payload, got, ok)
			}
		})
	}
}
