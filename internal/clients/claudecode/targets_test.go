package claudecode_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
)

// AC1, AC3: what each tool call names, as its input writes it.
func TestProfile_ToolTargets(t *testing.T) {
	cases := []struct {
		label, tool, input string
		paths              []string
		command            string
	}{
		{"bash_whole_command", "Bash", `{"command":"cd app\ncat .env","description":"read"}`, nil, "cd app\ncat .env"},
		{"read", "Read", `{"file_path":"/srv/.env"}`, []string{"/srv/.env"}, ""},
		{"write", "Write", `{"file_path":"a/server.pem","content":"x"}`, []string{"a/server.pem"}, ""},
		{"edit", "Edit", `{"file_path":".env","old_string":"a","new_string":"b"}`, []string{".env"}, ""},
		{"multi_edit", "MultiEdit", `{"file_path":".env","edits":[{"old_string":"a","new_string":"b"}]}`, []string{".env"}, ""},
		{"notebook", "NotebookEdit", `{"notebook_path":"n.ipynb","new_source":"x"}`, []string{"n.ipynb"}, ""},
		{"grep_folder_and_filter", "Grep", `{"pattern":"KEY","path":"/srv","glob":"**/.env"}`, []string{"/srv", "**/.env"}, ""},
		{"grep_filter_only", "Grep", `{"pattern":".env","glob":"*.pem"}`, []string{"*.pem"}, ""},
		{"grep_pattern_is_no_path", "Grep", `{"pattern":".env"}`, nil, ""},
		{"glob", "Glob", `{"pattern":"**/*.pem","path":"/srv"}`, []string{"**/*.pem", "/srv"}, ""},
		{"glob_pattern_only", "Glob", `{"pattern":".env*"}`, []string{".env*"}, ""},
		{"no_file", "Read", `{}`, nil, ""},
		{"unknown_tool", "mcp__x__read", `{"file_path":".env","command":"cat .env"}`, nil, ""},
		{"broken_json", "Read", `{"file_path":".env"`, nil, ""},
		{"broken_bash", "Bash", `not json`, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			paths, command := claudecode.Profile{}.ToolTargets(tc.tool, []byte(tc.input))
			if !slices.Equal(paths, tc.paths) || command != tc.command {
				t.Errorf("ToolTargets(%q, %s) = %q, %q; want %q, %q", tc.tool, tc.input, paths, command, tc.paths, tc.command)
			}
		})
	}
}

// E3: a tool's output as its end hook carries it.
func TestProfile_ToolOutputOf(t *testing.T) {
	cases := []struct {
		label, payload, want string
		ok                   bool
	}{
		{"string", `{"tool_name":"Bash","tool_response":"line one\nline two"}`, "line one\nline two", true},
		{"object", `{"tool_response":{"stdout":"a","stderr":""}}`, `{"stdout":"a","stderr":""}`, true},
		{"array", `{"tool_response":[{"type":"text","text":"a"}]}`, `[{"type":"text","text":"a"}]`, true},
		{"failed", `{"tool_name":"Bash","error":"Exit code 1\nno such file","is_interrupt":false}`, "Exit code 1\nno such file", true},
		{"none", `{"tool_name":"Bash","tool_input":{"command":"ls"}}`, "", false},
		{"broken_json", `{"tool_response":"a"`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			got, ok := claudecode.Profile{}.ToolOutputOf([]byte(tc.payload))
			if got != tc.want || ok != tc.ok {
				t.Errorf("ToolOutputOf(%s) = %q, %v; want %q, %v", tc.payload, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// AC13: the lines of an output that say something was not allowed, and only those.
func TestProfile_RefusedLines(t *testing.T) {
	block := "<sandbox_violations>\ncat(12) deny(1) file-read-data /w/.env\n</sandbox_violations>"
	cases := []struct {
		label, output string
		want          []string
	}{
		{"system error", "a\ncat: .env: Operation not permitted\nb", []string{"cat: .env: Operation not permitted"}},
		{"other spelling", "open /w/.env: permission denied", []string{"open /w/.env: permission denied"}},
		{"write", "sh: .env: Read-only file system", []string{"sh: .env: Read-only file system"}},
		{"sandbox block", "out\n" + block + "\nafter", strings.Split(block, "\n")},
		{"denied call", "Permission to use Read has been denied.", []string{"Permission to use Read has been denied."}},
		{"json output", `{"stdout":"x .env.local\ny","stderr":"cat: .env: Permission denied\n"}`, []string{`y","stderr":"cat: .env: Permission denied`}},
		{"ordinary failure", "cat: .env: No such file or directory", nil},
		{"none", "PORT=8080", nil},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got := (claudecode.Profile{}).RefusedLines(tc.output); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RefusedLines(%q) = %q, want %q", tc.output, got, tc.want)
			}
		})
	}
}
