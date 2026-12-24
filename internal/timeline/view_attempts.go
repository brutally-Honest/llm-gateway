package timeline

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// A tool call that names a secret file touched it only when the call really went through.
// One that was stopped or failed is an attempt (spec 063 AC13).

// RefusalReader is optional on ViewRules: it returns the lines of a tool's output that say
// something was not allowed, by the client, its sandbox or the operating system.
type RefusalReader interface {
	RefusedLines(output string) []string
}

// Refusals is what a tool's output says was not allowed: whether anything was, and the
// secret files those lines name.
type Refusals struct {
	Any   bool
	Files []string
}

// refusalsIn reads the refusals in a tool's whole output; r may be any value, and one that
// is no RefusalReader finds none.
func refusalsIn(r any, s SecretRules, output string) Refusals {
	rr, ok := r.(RefusalReader)
	if !ok || s == nil {
		return Refusals{}
	}
	var out Refusals
	for _, line := range rr.RefusedLines(output) {
		out.Any = true
		for _, w := range strings.FieldsFunc(line, func(c rune) bool { return unicode.IsSpace(c) || strings.ContainsRune(`:;,'"()[]<>=`+"`", c) }) {
			if s.SecretFile(w) {
				out.Files = appendNew(out.Files, w)
			}
		}
	}
	return out
}

// names reports whether a refused line names the file at the whole path full. The error may
// spell the path another way, so the file name decides.
func (r Refusals) names(full string) bool {
	return slices.ContainsFunc(r.Files, func(f string) bool { return filepath.Base(f) == filepath.Base(full) })
}

// The outcomes of a SecretTouch that is an attempt.
const (
	tryBlocked  = "blocked"       // the client, its sandbox or the system did not allow it
	tryFailed   = "failed"        // the tool ran and failed
	tryNoResult = "no result yet" // nothing says how it ended
)

// outcome is why the call did not touch the file at the whole path full, or "" when it did.
// An output that names the file as refused counts even when the command succeeded: a pipe
// hides the failure of its first part.
func (t *vtool) outcome(full string) string {
	switch {
	case t.refused.names(full), t.ended == core.PhasePermissionDenied:
		return tryBlocked
	case t.hasResult && !t.resultErr: // it ran, also when no hook of it arrived
		return ""
	case t.ended == "" && t.chip == ChipNotRun:
		return tryBlocked
	case t.ended == core.PhasePostToolFailed, t.resultErr, t.chip == ChipFailed:
		if t.refused.Any {
			return tryBlocked
		}
		return tryFailed
	case t.ended == core.PhasePostTool, t.chip == ChipOK:
		return ""
	}
	return tryNoResult
}

// endedAs keeps the phase that says most about how the call ended: one that ran wins over
// one that failed, and that over one that was denied, since a denied call may be allowed
// later.
func (t *vtool) endedAs(p core.HarnessPhase) {
	if t.ended == "" || t.ended == core.PhasePermissionDenied || p == core.PhasePostTool {
		t.ended = p
	}
}

// triedTo is an attempt in words: "Tried to read .env (blocked)". A tool named by several
// words is told by its last one; a command is taken to read the file it names.
func triedTo(t *vtool, inCommand bool, path, outcome string) string {
	verb := "read"
	if !inCommand {
		i := strings.LastIndexFunc(t.name, unicode.IsUpper)
		verb = strings.ToLower(t.name[max(i, 0):])
	}
	return "Tried to " + verb + " " + path + " (" + outcome + ")"
}

// attemptItems is the attempts as "Needs a look" items: information, not a warning.
func attemptItems(tries []SecretTouch) []LookItem {
	var out []LookItem
	for _, s := range tries {
		it := LookItem{Kind: LookSecretTry, Tone: "info", Glyph: "⊘", Title: s.What, Sub: s.Where + " · " + strings.Join(s.By, ", "),
			Go: "Open", Target: Target{Kind: "tool", ID: s.ToolID, Turn: s.Turn}}
		if s.Count > 1 {
			it.Sub += " · " + plural(s.Count, "time", "times")
		}
		out = append(out, it)
	}
	return out
}
