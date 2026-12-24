package claudecode

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// toolInput is every field a Claude Code tool's input may carry that a summary reads.
type toolInput struct {
	Command      string `json:"command"`
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Path         string `json:"path"`
	Pattern      string `json:"pattern"`
	URL          string `json:"url"`
	Query        string `json:"query"`
	Skill        string `json:"skill"`
	SubagentType string `json:"subagent_type"`
	Description  string `json:"description"`
	OldString    string `json:"old_string"`
	NewString    string `json:"new_string"`
	Content      string `json:"content"`
	NewSource    string `json:"new_source"`
	Edits        []struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	} `json:"edits"`
}

// SummarizeTool turns a Claude Code tool call into a line (spec 016 AC5): Bash its
// command; Read, Write, Edit, MultiEdit and NotebookEdit their file, with the lines an
// edit adds and removes; Grep its pattern and folder; Glob its pattern; WebFetch its URL
// without the scheme; WebSearch its query; Skill its name; Agent its type and description;
// AskUserQuestion how many questions and their headers.
// Any other tool is "other" with no argument, so it shows by name alone.
func (Profile) SummarizeTool(name string, input []byte, workDir string) core.ToolSummary {
	out := core.ToolSummary{Kind: core.ToolOther, Added: -1, Removed: -1}
	var in toolInput
	if json.Unmarshal(input, &in) != nil {
		in = toolInput{}
	}
	path := func(p string) string {
		if p == "" {
			return ""
		}
		return absIn(p, workDir)
	}
	switch name {
	case "Bash":
		out.Kind, out.Arg = core.ToolCommand, oneLine(in.Command)
	case "Read":
		out.Kind, out.Path = core.ToolFile, path(in.FilePath)
	case "Write":
		out.Kind, out.Path = core.ToolFile, path(in.FilePath)
		out.Added, out.Removed = lineCount(in.Content), -1
	case "Edit":
		out.Kind, out.Path = core.ToolFile, path(in.FilePath)
		out.Added, out.Removed = editLines(in.OldString, in.NewString)
	case "MultiEdit":
		out.Kind, out.Path = core.ToolFile, path(in.FilePath)
		out.Added, out.Removed = 0, 0
		for _, e := range in.Edits {
			a, r := editLines(e.OldString, e.NewString)
			out.Added, out.Removed = out.Added+a, out.Removed+r
		}
	case "NotebookEdit":
		out.Kind, out.Path = core.ToolFile, path(in.NotebookPath)
	case "Grep":
		out.Kind, out.Path = core.ToolSearch, path(in.Path)
		out.Arg = "“" + in.Pattern + "”"
	case "Glob":
		out.Kind, out.Arg, out.Path = core.ToolSearch, in.Pattern, path(in.Path)
	case "WebFetch":
		out.Kind = core.ToolFetch
		out.Arg = strings.TrimPrefix(strings.TrimPrefix(in.URL, "https://"), "http://")
	case "WebSearch":
		out.Kind, out.Arg = core.ToolFetch, in.Query
	case "Skill":
		out.Kind, out.Arg = core.ToolSkill, in.Skill
	case "Agent":
		out.Kind = core.ToolAgent
		out.Arg = strings.Join(nonEmpty(in.SubagentType, in.Description), " · ")
	case askTool:
		out.Kind, out.Arg = core.ToolAsk, askSummary(input)
	}
	return out
}

// oneLine is a command's first line, with " …" when more follow.
func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + " …"
	}
	return s
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// lineCount is how many lines s holds; a last line without a newline counts.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// editLines is the lines an edit adds and removes: the old and new text with their common
// leading and trailing lines left out.
func editLines(oldS, newS string) (added, removed int) {
	a, b := strings.Split(oldS, "\n"), strings.Split(newS, "\n")
	if oldS == "" {
		a = nil
	}
	if newS == "" {
		b = nil
	}
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return len(b), len(a)
}

var _ core.ToolSummarizer = Profile{}

// ToolTargets lists the files a Claude Code tool call names, as its input writes them, and
// the whole command of a Bash call (spec 063): the file of Read, Write, Edit, MultiEdit and
// NotebookEdit; the folder and the file filter of Grep; the pattern and folder of Glob.
func (Profile) ToolTargets(name string, input []byte) (paths []string, command string) {
	var in struct {
		toolInput
		Glob string `json:"glob"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil, ""
	}
	switch name {
	case "Bash":
		return nil, in.Command
	case "Read", "Write", "Edit", "MultiEdit":
		return nonEmpty(in.FilePath), ""
	case "NotebookEdit":
		return nonEmpty(in.NotebookPath), ""
	case "Grep":
		return nonEmpty(in.Path, in.Glob), ""
	case "Glob":
		return nonEmpty(in.Pattern, in.Path), ""
	}
	return nil, ""
}

// refusals are the words of an output that says something was not allowed: the operating
// system's errors, which a sandboxed command prints too, and Claude Code's own answers to a
// tool call that was denied or rejected. A first letter that may be a capital is left out.
var refusals = []string{
	"peration not permitted", "ermission denied", "ead-only file system",
	"has been denied", "was denied by", "denied by your permission settings",
	"haven't granted it yet", "tool use was rejected", sandboxOpen,
}

// The block Claude Code adds to a command's output with what its sandbox stopped.
const sandboxOpen, sandboxClose = "<sandbox_violations>", "</sandbox_violations>"

// RefusedLines returns the lines of a tool's output that say something was not allowed
// (spec 063 AC13), those of a sandbox block included.
func (Profile) RefusedLines(output string) []string {
	refused := func(text string) bool {
		return slices.ContainsFunc(refusals, func(w string) bool { return strings.Contains(text, w) })
	}
	if !refused(output) {
		return nil
	}
	var out []string
	inBlock := false
	// an output kept as JSON has its line breaks escaped
	for line := range strings.SplitSeq(strings.ReplaceAll(output, `\n`, "\n"), "\n") {
		inBlock = inBlock || strings.Contains(line, sandboxOpen)
		if inBlock || refused(line) {
			out = append(out, line)
		}
		inBlock = inBlock && !strings.Contains(line, sandboxClose)
	}
	return out
}

// ToolOutputOf reads a tool's output from the payload of the hook that reports its end: the
// tool_response of a tool that ran, as text when it is a string, else as the JSON sent, or
// the error of one that failed.
func (Profile) ToolOutputOf(payload []byte) (string, bool) {
	var v struct {
		Response json.RawMessage `json:"tool_response"`
		Error    string          `json:"error"`
	}
	if json.Unmarshal(payload, &v) != nil {
		return "", false
	}
	if len(v.Response) == 0 {
		return v.Error, v.Error != ""
	}
	var s string
	if json.Unmarshal(v.Response, &s) == nil {
		return s, true
	}
	return string(v.Response), true
}
