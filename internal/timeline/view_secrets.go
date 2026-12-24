package timeline

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// SecretRules are the rules for secret files and secret values (spec 063). They answer with
// names, never with a value; *secretscan.Rules is one. A value of this type is compared to
// tell whether a cached build was made with the same rules.
type SecretRules interface {
	// SecretFile reports whether a path or a glob names a secret file.
	SecretFile(path string) bool
	// CommandFiles lists the secret files a shell command names, as written there.
	CommandFiles(command string) []string
	// Find names the kinds of secret in a text.
	Find(text string) []string
}

// ToolTargeter is optional on ViewRules: it says which files a tool call's input names, as
// written there, and the whole command of a shell call (a tool line keeps only its first
// line). Without it a file or search tool's path is all that is known.
type ToolTargeter interface {
	ToolTargets(name string, input []byte) (paths []string, command string)
}

// NamedFiles are the files one tool call names: what its input points at, and the secret
// files its shell command names.
type NamedFiles struct{ Paths, InCommand []string }

func namedFiles(r ToolTargeter, s SecretRules, name, input string) *NamedFiles {
	paths, command := r.ToolTargets(name, []byte(input))
	return &NamedFiles{Paths: paths, InCommand: s.CommandFiles(command)}
}

// ToolOutputReader is optional on ViewRules: it reads a tool's output from the payload of
// the hook that reports the tool's end, for a tool no captured call carried the result of.
type ToolOutputReader interface {
	ToolOutputOf(payload []byte) (string, bool)
}

// The kinds and places of a SecretTouch.
const (
	SecretFileTouch = "file"  // a secret file was read, searched, written or named
	SecretValue     = "value" // a text holds a value in a known key format
)

// SecretTouch is one secret a session touched. It holds a file's path or the name of a key
// format, never a value or a part of one.
type SecretTouch struct {
	Kind string `json:"kind"` // file or value
	// What is the touch in words: "Read .env", "AWS access key in a tool result".
	What string `json:"what"`
	// Format is the key format of a value: "AWS access key".
	Format string `json:"format,omitempty"`
	// Path and FullPath are a file's path as the page shows it, and whole.
	Path     string `json:"path,omitempty"`
	FullPath string `json:"full_path,omitempty"`
	// By names the tools, in the order they ran; empty for a prompt or a change with no tool.
	By []string `json:"by,omitempty"`
	// Where is the place in words, Turn its number (0: before the first prompt or between
	// turns), ToolID the first tool call, and Count how many calls or changes it stands for.
	Where  string `json:"where"`
	Turn   int    `json:"turn,omitempty"`
	ToolID string `json:"tool_id,omitempty"`
	Count  int    `json:"count"`
	// Outcome is why an attempt did not touch the file: blocked, failed or "no result yet".
	Outcome string `json:"outcome,omitempty"`

	at      int64
	outside string // the whole path of a change seen with no tool running; "" for any other touch
}

// hiddenPath stands for a path that itself looks like it holds a secret value.
const hiddenPath = "a secret file"

// hookSecrets looks for secrets in the output a tool's end hook carries, when no captured
// call carried the result.
func (b *builder) hookSecrets(t *vtool, h store.HookRow) {
	if b.in.Secrets == nil || t.hasResult || t.secrets != nil || t.refused.Any || h.PayloadHash == "" {
		return
	}
	r, ok := b.in.Rules.(ToolOutputReader)
	if !ok {
		return
	}
	if text, ok := r.ToolOutputOf(b.content(h.PayloadHash)); ok {
		t.secrets, t.refused = b.in.Secrets.Find(text), refusalsIn(b.in.Rules, b.in.Secrets, text)
	}
}

// touchSet gathers touches by key, in the order they were first seen.
type touchSet struct {
	byKey map[string]*SecretTouch
	order []*SecretTouch
}

// add counts one more touch under key, made by the tool named by, or by none ("").
func (s *touchSet) add(key, by string, t SecretTouch) {
	old, ok := s.byKey[key]
	if !ok {
		old = &t
		s.byKey[key] = old
		s.order = append(s.order, old)
	}
	old.Count++
	old.By = appendNew(old.By, by)
}

// list is the touches by time.
func (s *touchSet) list() []SecretTouch {
	sort.SliceStable(s.order, func(i, j int) bool { return s.order[i].at < s.order[j].at })
	out := make([]SecretTouch, 0, len(s.order))
	for _, t := range s.order {
		out = append(out, *t)
	}
	return out
}

// secretTouches lists the secrets the session touched, by time: secret files its tools
// named and its effects changed, and secrets in its prompts and tool output. A tool call on
// a secret file that did not go through is in tried instead.
func (b *builder) secretTouches() (touched, tried []SecretTouch) {
	set, tries := &touchSet{byKey: map[string]*SecretTouch{}}, &touchSet{byKey: map[string]*SecretTouch{}}
	if b.in.Secrets == nil {
		return set.list(), tries.list()
	}
	covered := map[string]bool{} // place and path of the files a tool is listed for
	for _, t := range b.toolOrder {
		b.toolTouches(set, tries, covered, t)
	}
	for _, e := range b.effects {
		b.effectTouch(set, covered, e)
	}
	for _, t := range b.turns {
		var found []string
		for _, c := range t.calls {
			if c.fact.Main { // a sub-agent's prompt is the model's text, not the user's
				for _, k := range c.secrets {
					found = appendNew(found, k)
				}
			}
		}
		for _, text := range []string{t.hookText, t.hookPrompt} {
			for _, k := range b.in.Secrets.Find(text) {
				found = appendNew(found, k)
			}
		}
		for _, k := range found {
			set.add("prompt\x00"+k+"\x00"+turnWhere(t.t.N), "", SecretTouch{Kind: SecretValue, What: k + " in a prompt",
				Format: k, Where: turnWhere(t.t.N), Turn: t.t.N, at: t.at})
		}
	}
	return set.list(), tries.list()
}

func coverKey(where, path string) string { return where + "\x00" + path }

// toolTouches adds the secret files one tool call names and the secrets in its output. A
// value in the output counts however the call ended; a file only when the call went
// through, else it goes to tries.
func (b *builder) toolTouches(set, tries *touchSet, covered map[string]bool, t *vtool) {
	if t.turn == nil {
		return
	}
	n := t.turn.t.N
	base := SecretTouch{Where: turnWhere(n), Turn: n, ToolID: t.id, at: toolAt(t)}
	for _, k := range t.secrets {
		s := base
		s.Kind, s.What, s.Format = SecretValue, k+" in a tool result", k
		set.add("result\x00"+k+"\x00"+base.Where, t.name, s)
	}
	touched := func(what, full string, inCommand bool) {
		s := base
		s.Kind = SecretFileTouch
		s.Path, s.FullPath = b.shownPath(full)
		if s.Outcome = t.outcome(full); s.Outcome != "" {
			s.What = triedTo(t, inCommand, s.Path, s.Outcome)
			tries.add(s.What+"\x00"+t.name+"\x00"+coverKey(s.Where, full), t.name, s)
			return
		}
		s.What = what + s.Path
		covered[coverKey(s.Where, full)] = true
		set.add("tool\x00"+t.name+"\x00"+coverKey(s.Where, full), t.name, s)
	}
	files := b.filesOf(t)
	for _, p := range files.Paths {
		if full := b.absPath(p, t.workDir); b.in.Secrets.SecretFile(full) {
			touched(t.name+" ", full, false)
		}
	}
	for _, p := range files.InCommand {
		touched(t.name+" command names ", b.absPath(p, t.workDir), true)
	}
}

// filesOf is what a tool call names: read from its whole input when the timeline was built,
// else here (a call seen only by hooks); without the client's rules, the path of a file or
// search tool and what a command's first line names.
func (b *builder) filesOf(t *vtool) NamedFiles {
	if t.files != nil {
		return *t.files
	}
	if r, ok := b.in.Rules.(ToolTargeter); ok {
		return *namedFiles(r, b.in.Secrets, t.name, t.input)
	}
	switch t.sum.Kind {
	case core.ToolCommand:
		return NamedFiles{InCommand: b.in.Secrets.CommandFiles(t.sum.Arg)}
	case core.ToolFile, core.ToolSearch:
		if t.sum.Path != "" {
			return NamedFiles{Paths: []string{t.sum.Path}}
		}
	}
	return NamedFiles{}
}

// effectTouch adds a change or a read of a secret file that no tool of its turn is already
// listed for. A read is known from the tool that asked for it, so one by a call that did not
// go through is none; a change was seen on the disk and always counts.
func (b *builder) effectTouch(set *touchSet, covered map[string]bool, e *vEffect) {
	if e.line.Kind != "change" && e.line.Kind != "read" || !b.in.Secrets.SecretFile(e.row.Path) {
		return
	}
	if e.line.Kind == "read" && e.tool != nil && e.tool.outcome(e.row.Path) != "" {
		return
	}
	where := e.line.Where
	switch {
	case where == "" && e.turn != nil:
		where = turnWhere(e.turn.t.N)
	case where == "":
		where = "outside any turn"
	}
	if covered[coverKey(where, e.row.Path)] {
		return
	}
	s := SecretTouch{Kind: SecretFileTouch, Where: where, Turn: e.line.Turn, at: e.row.At}
	s.Path, s.FullPath = b.shownPath(e.row.Path)
	verb := "changed"
	switch {
	case e.line.Kind == "read":
		verb = "read"
	case e.row.Change == string(core.FileCreated) || e.row.Change == string(core.FileDeleted):
		verb = e.row.Change
	}
	s.What = s.Path + " " + verb
	by := ""
	if e.tool != nil {
		s.ToolID, by = e.tool.id, e.tool.name
	}
	if e.label.Label == string(core.AttrOutside) {
		s.What, s.outside = s.What+" with no tool running", e.row.Path
	}
	set.add("effect\x00"+s.What+"\x00"+s.Where, by, s)
}

// absPath makes a path a tool names absolute: from the folder the tool ran in, else the
// session's; "~/" is the home folder.
func (b *builder) absPath(p, workDir string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok && b.in.Home != "" {
		return filepath.Join(b.in.Home, rest)
	}
	if workDir == "" {
		workDir = b.folder
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "~") || workDir == "" {
		return filepath.Clean(p)
	}
	return filepath.Join(workDir, p)
}

// shownPath is a secret file's path as the page shows it and whole. A path that itself
// holds a secret value is not shown at all.
func (b *builder) shownPath(full string) (shown, whole string) {
	if len(b.in.Secrets.Find(full)) > 0 {
		return hiddenPath, ""
	}
	return b.display(full), full
}

// secretItems is the touches as "Needs a look" items.
func (b *builder) secretItems(touches []SecretTouch) []LookItem {
	var out []LookItem
	for _, s := range touches {
		it := LookItem{Kind: LookSecret, Tone: "warn", Glyph: "!", Title: s.What, Sub: s.Where, Go: "Open"}
		if s.Kind == SecretValue && len(s.By) > 0 {
			it.Sub += " · " + strings.Join(s.By, ", ")
		}
		if s.Count > 1 {
			it.Sub += " · " + plural(s.Count, "time", "times")
		}
		switch {
		case s.ToolID != "":
			it.Target = Target{Kind: "tool", ID: s.ToolID, Turn: s.Turn}
		case s.FullPath != "":
			it.Target = Target{Kind: "file", ID: s.FullPath, Turn: s.Turn}
		default:
			it.Go, it.Target = "Show "+s.Where, Target{Kind: "turn", Turn: s.Turn}
		}
		out = append(out, it)
	}
	return out
}
