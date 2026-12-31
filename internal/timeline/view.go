package timeline

import (
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The session view (spec 016, ADR 0016): one session as the page
// shows it. BuildView computes every fact once; the browser only formats it.
// Times are RFC 3339 in UTC, durations milliseconds; a nil pointer is unknown, never 0.

// ViewRules is the client knowledge the view needs; a nil ViewRules means no side calls,
// prompts taken whole, no generated titles and no agent tools.
type ViewRules interface {
	FactRules
	// SplitReminders returns a prompt as the text the user wrote and its reminder blocks.
	SplitReminders(text string) (body string, reminders []string)
	// TitleOf extracts a generated title from a response; false when unusable.
	TitleOf(responseText string) (string, bool)
}

// SideCallNamer is optional on ViewRules: it names a side call in words ("quota probe").
type SideCallNamer interface {
	SideCallName(userTexts []string) string
}

// PromptTitler is optional on ViewRules and on DigestRules: it gives the title of a prompt
// (reminders removed) with its wrappers taken off, and whether the text was added by the
// client itself, which a session title skips (046). Without it a title is the prompt.
type PromptTitler interface {
	PromptTitle(prompt string) (title string, synthetic bool)
}

// EffectLabel is an effect's attribution (spec 015) as the view reads it.
type EffectLabel struct {
	Label      string
	Tool       *LabelTool
	Candidates []LabelTool
	Client     string
}

// LabelTool names one tool call an effect label points at.
type LabelTool struct{ ID, Name, AgentID string }

// UnassignedConn is a connection the gateway could not give a session, seen while this
// session ran (spec 016 AC9).
type UnassignedConn struct {
	Host  string
	Port  int
	At    int64
	Label EffectLabel
}

// ViewInput is everything BuildView reads. Entries, Facts and Exchanges are one timeline
// build; Hooks are the session's hook rows; Labels[i] is Effects[i]'s attribution.
type ViewInput struct {
	Session store.SessionRow
	// Source is where the session ran when that was not a terminal.
	Source     store.SessionSource
	Entries    []Entry
	Facts      map[string]*CallFact
	Exchanges  map[string]store.ExchangeRow
	Hooks      []store.HookRow
	Effects    []store.EffectRow
	Labels     []EffectLabel
	Unassigned []UnassignedConn
	Rules      ViewRules
	Summarizer core.ToolSummarizer
	Prompts    core.PromptReader
	// Background tells a background task's prompt from a typed one; nil reads every
	// prompt as typed.
	Background core.BackgroundPromptReader
	// Secrets are the rules for secret files and values (spec 063); nil points out none.
	Secrets SecretRules
	// Orgs are the labels of the organisations the session's responses named (spec 064).
	Orgs []string
	// Content reads stored content by hash (hook tool inputs and prompt payloads); nil
	// reads nothing.
	Content func(hash string) []byte
	// Lines gives a file change's lines added and removed from its stored versions; ok is
	// false when they are not known. Nil knows none.
	Lines func(e store.EffectRow) (added, removed int, ok bool)
	// Active is true while the session is active (its last activity is recent).
	Active bool
	// Home is the gateway user's home folder, shown as "~"; "" shows paths whole.
	Home    string
	Version string
	// OldGrouping builds the turns as version 1 of the JSON export knows them: a sub-agent's
	// steps nested in its Agent call, reports and "!" messages as turns of their own, and none
	// of the fields spec 070 added. Only the JSON export sets it, and no cache keeps such a view.
	OldGrouping bool
	// TextLimit is the most bytes of text the page shows for one entry (the timeline's
	// cut); a turn's typed prompt is never cut, its reminders share what is left. 0 means
	// DefaultEntryLimit.
	TextLimit int
}

// PromptFromHook is Turn.PromptSource for a prompt read from the turn's prompt hook.
const PromptFromHook = "hook"

// AnswerFromHook is Turn.AnswerSource for an answer read from the turn's end hook.
const AnswerFromHook = "hook"

// Mark is a status as glyph and word; the colour only ever repeats it.
type Mark struct {
	Glyph string `json:"glyph"`
	Word  string `json:"word"`
}

// View is one session's page.
type View struct {
	Version   string     `json:"version"`
	Overview  Overview   `json:"overview"`
	SideCalls []SideCall `json:"side_calls"`
	// Secrets is every secret the session touched (spec 063), also the ones past the eight
	// items "Needs a look" shows; it names files and kinds of key, never a value.
	Secrets []SecretTouch `json:"secrets"`
	// SecretAttempts is every tool call that named a secret file and was blocked, failed or
	// has no result yet; none of them is in Secrets.
	SecretAttempts []SecretTouch `json:"secret_attempts"`
	Turns          []Turn        `json:"turns"`
	// Agents are the session's sub-agents (spec 070), in the order of their first calls, a
	// parent before its children.
	Agents   []Agent      `json:"agents,omitempty"`
	Between  []Between    `json:"between"`
	Files    FilesList    `json:"files"`
	Commands CommandsList `json:"commands"`
	Sites    SitesList    `json:"sites"`
	Context  ContextView  `json:"context"`
}

// Overview is the top of the page (AC2).
type Overview struct {
	Title       string   `json:"title"`
	TitleSource string   `json:"title_source"` // generated, prompt, hooks_only, no_prompt
	TitleCall   int      `json:"title_call,omitempty"`
	Status      Mark     `json:"status"`
	From        string   `json:"from,omitempty"`
	To          string   `json:"to,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	FolderFull  string   `json:"folder_full,omitempty"`
	Account     Account  `json:"account"`
	Models      []string `json:"models"`
	Client      string   `json:"client"`
	Key         string   `json:"key"`
	SessionOrigin
	// Turns counts what the user typed: prompts and "!" commands together.
	Turns        int        `json:"turns"`
	Prompts      int        `json:"prompts,omitempty"`
	UserCommands int        `json:"user_commands,omitempty"`
	Split        *Split     `json:"split,omitempty"` // set when the session has sub-agents
	Calls        int        `json:"calls"`
	Time         TimeCard   `json:"time"`
	Files        FilesCard  `json:"files"`
	Commands     CmdCard    `json:"commands"`
	Sites        SitesCard  `json:"sites"`
	Context      CtxCard    `json:"context"`
	NeedsLook    []LookItem `json:"needs_look"`
	MoreLook     int        `json:"more_look"`
	// LookKinds counts every "Needs a look" item by kind, the ones past maxLook included,
	// in a fixed order; empty when nothing needs a look (017 AC2).
	LookKinds []LookKind `json:"look_kinds"`
	// HeldLook, in a view built as not active, counts by kind the items a live view would
	// hold back while the last turn runs (051 D39). The sessions list's memo is built that
	// way and takes them off while the session is active. Not sent to the page.
	HeldLook []LookKind `json:"-"`
	// ModelsByOwner is every known model of the session, side calls' included: the main agent's
	// most used first, then the others by use. For the sessions list; not sent to the page.
	ModelsByOwner []string  `json:"-"`
	Tokens        TokenLine `json:"tokens"`
	// Empty is the empty-state line of a session with no turns; "" otherwise.
	Empty string `json:"empty,omitempty"`
}

// TimeCard is the session's clock time in four parts: model, tools, waiting (inside turns,
// summed from the turn headers) and between turns (the clock no turn covers: before the
// first prompt, from one turn's end to the next prompt, after the last). The four sum to
// the clock as a turn's three do, when model and tool time do not overlap.
type TimeCard struct {
	ClockMS   int64 `json:"clock_ms"`
	ModelMS   int64 `json:"model_ms"`
	ToolMS    int64 `json:"tool_ms"`
	WaitMS    int64 `json:"wait_ms"`
	BetweenMS int64 `json:"between_ms"`
}

// FilesCard counts changed and read files; Added and Removed sum the known line counts.
type FilesCard struct {
	Changed int `json:"changed"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Read    int `json:"read"`
}

// CmdCard counts shell commands and names the longest, whole: the page clamps it to one
// line.
type CmdCard struct {
	Count     int    `json:"count"`
	Longest   string `json:"longest,omitempty"`
	LongestMS *int64 `json:"longest_ms,omitempty"`
}

// SitesCard counts hosts and connections.
type SitesCard struct {
	Count       int `json:"count"`
	Connections int `json:"connections"`
}

// CtxCard is the last main-thread call's context.
type CtxCard struct {
	Last *int64 `json:"last"`
}

// TokenLine sums every call's tokens; Incomplete is true when some call did not report.
type TokenLine struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheWrite *int64 `json:"cache_write"`
	CacheRead  *int64 `json:"cache_read"`
	Incomplete bool   `json:"incomplete"`
	// Cost is the session's API-equivalent cost, side calls included (spec 020 AC7, AC8).
	Cost cost.TotalJSON `json:"cost"`
}

// LookItem is one "Needs a look" entry; Target says what it opens or where it scrolls.
type LookItem struct {
	// Kind is the item's kind: one of the Look* constants.
	Kind   string `json:"kind"`
	Tone   string `json:"tone"` // bad, warn, info
	Glyph  string `json:"glyph"`
	Title  string `json:"title"`
	Sub    string `json:"sub"`
	Go     string `json:"go"`
	Target Target `json:"target"`
}

// The kinds of "Needs a look" item, in the order the list and LookKinds show them.
const (
	LookSecret     = "secret_touched" // a secret file touched, or a secret in a prompt or tool output
	LookSecretTry  = "secret_attempt" // a tool call on a secret file that did not go through
	LookFailedTool = "failed_tool"    // a tool call that failed
	LookFailedCall = "failed_call"    // a model call outside side calls that errored
	LookOutside    = "outside_change" // a file changed with no tool running
	LookUnpinned   = "unpinned"       // effects not pinned to one tool call
	LookHooksOnly  = "hooks_only_turn"
	LookUnmatched  = "unmatched" // a tool that ran with no captured call asking for it
)

// lookOrder is the fixed order of the kinds, with the words for one and for several.
var lookOrder = []struct{ kind, one, many string }{
	{LookSecret, "secret touched", "secrets touched"},
	{LookSecretTry, "secret attempt", "secret attempts"},
	{LookFailedTool, "failed tool call", "failed tool calls"},
	{LookFailedCall, "failed model call", "failed model calls"},
	{LookOutside, "change with no tool running", "changes with no tool running"},
	{LookUnpinned, "group of effects not pinned to one tool call", "groups of effects not pinned to one tool call"},
	{LookHooksOnly, "hooks-only turn", "hooks-only turns"},
	{LookUnmatched, "unmatched tool call", "unmatched tool calls"},
}

// LookKind is how many "Needs a look" items are of one kind, with that in words
// ("2 failed tool calls").
type LookKind struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
	Words string `json:"words"`
}

// lookKinds counts items by kind in lookOrder.
func lookKinds(items []LookItem) []LookKind {
	n := map[string]int{}
	for _, it := range items {
		n[it.Kind]++
	}
	out := []LookKind{}
	for _, k := range lookOrder {
		if c := n[k.kind]; c > 0 {
			out = append(out, LookKind{Kind: k.kind, Count: c, Words: plural(c, k.one, k.many)})
		}
	}
	return out
}

// Target is a place on the page: a tool, file, site or call to open, or a turn, a
// between block or a several-running group to show.
type Target struct {
	Kind string `json:"kind,omitempty"` // tool, file, site, call, turn, between, several
	ID   string `json:"id,omitempty"`
	Turn int    `json:"turn,omitempty"`
}

// SideCall is one call the client makes on its own behalf: never a turn, never an error.
type SideCall struct {
	N          int    `json:"n"`
	ExchangeID string `json:"exchange_id"`
	Name       string `json:"name"`
	At         string `json:"at"`
	DurMS      int64  `json:"dur_ms"`
	Status     string `json:"status"`
	Agent      string `json:"agent,omitempty"` // the sub-agent it was made for, by name
	// Origin is where the call comes from, "" for one the proxy captured.
	Origin string `json:"origin,omitempty"`
}

// Turn is one prompt and what followed it (AC4).
type Turn struct {
	N    int    `json:"n"`
	Hash string `json:"hash"`
	// Kind is TurnCommand or TurnMessage; "" is a typed prompt.
	Kind string `json:"kind,omitempty"`
	// Command is the "!" command of a TurnCommand.
	Command *UserCommand `json:"command,omitempty"`
	// Agents are the ids of the sub-agents started in the turn. The turn's steps and counts are
	// the main agent's only; its times cover the sub-agents it started too.
	Agents []string `json:"agents,omitempty"`
	Prompt string   `json:"prompt"`
	// Title is the prompt as a heading: wrappers taken off, whitespace collapsed, cut to
	// titleRunes (046). Prompt stays the full text.
	Title string `json:"title"`
	// PromptSource is PromptFromHook when the stored request held no typed text and the
	// prompt is the turn's prompt hook's (spec 056 AC3); "" when it is the stored text.
	PromptSource string `json:"prompt_source,omitempty"`
	// RemindersOmitted is how many bytes of reminder text this page leaves out to keep the
	// typed text whole (spec 056 AC1); the stored request is complete.
	RemindersOmitted int `json:"reminders_omitted_bytes,omitempty"`
	// MessageOmitted is how many bytes at the end of the prompt's message the page could
	// not show, when its whole text could not be read back; the stored request is
	// complete (spec 056 AC2).
	MessageOmitted int      `json:"message_omitted_bytes,omitempty"`
	Reminders      []string `json:"reminders,omitempty"`
	At             string   `json:"at"`
	Models         []string `json:"models,omitempty"` // models of the turn's calls, in first-use order
	End            *Mark    `json:"end,omitempty"`    // set when the turn has no final answer
	ClockMS        int64    `json:"clock_ms"`
	ModelMS        int64    `json:"model_ms"`
	ToolMS         int64    `json:"tool_ms"`
	WaitMS         int64    `json:"wait_ms"`
	// StartNS is At as unix nanoseconds, and ToolOnlyMS the time a tool ran and no model call
	// did, so that ModelMS, ToolOnlyMS and WaitMS add up to ClockMS (074). Both are 0 in a turn
	// without times, and neither is a part of the view as it is served, exported or hashed.
	StartNS    int64 `json:"-"`
	ToolOnlyMS int64 `json:"-"`
	HooksOnly  bool  `json:"hooks_only,omitempty"`
	// CallsUnread marks a HooksOnly turn of a session whose calls come from its file: they were
	// not read yet, or could not be, which is not the same as none.
	CallsUnread bool `json:"calls_unread,omitempty"`
	// Background marks a turn the client started itself to hand the model a finished
	// background task's result: its prompt is that notice, not text the user typed (018).
	Background bool         `json:"background,omitempty"`
	Counts     TurnCounts   `json:"counts"`
	Steps      []Step       `json:"steps,omitempty"`
	HookTools  []ToolLine   `json:"hook_tools,omitempty"`
	Loose      []EffectLine `json:"loose,omitempty"`
	Answer     string       `json:"answer,omitempty"`
	AnswerCall int          `json:"answer_call,omitempty"`
	// AnswerSource is AnswerFromHook when no stored call has the answer and its text is the
	// turn-end hook's, without tokens; "" otherwise.
	AnswerSource string `json:"answer_source,omitempty"`
	// Figure is how the turn's work is drawn between its prompt and answer (027 C4b):
	// FigureBoxes, one column per model call with its tool calls under it, for a short
	// turn; FigureList, one line per call in the All panel, for a long one; empty when
	// there is nothing to draw.
	Figure string `json:"figure,omitempty"`
	// Running is set on the last turn of an active session while it has no final answer,
	// a hooks-only one included (051 #31): its calls may still be on their way to the store.
	Running bool `json:"running,omitempty"`
	// synthetic is set when Title names text the client added by itself.
	synthetic bool
}

// The turn kinds other than a typed prompt.
const (
	TurnCommand = "command" // a "!" command the user ran
	TurnMessage = "message" // a message from a separate session
)

// UserCommand is a command the user ran themselves. The client never says how it ended or
// how long it took.
type UserCommand struct {
	Text   string `json:"text"`
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
	// Omitted is how many bytes of output this page leaves out; the stored request has all.
	Omitted int `json:"omitted_bytes,omitempty"`
	// Waited: it reached the model together with what the user typed next. Replied: the model
	// answered it.
	Waited  bool `json:"waited,omitempty"`
	Replied bool `json:"replied,omitempty"`
}

// Split is the session's figures as the main agent's and all sub-agents', which add up to
// the session's.
type Split struct {
	Main      Totals `json:"main"`
	Subagents Totals `json:"subagents"`
	Agents    int    `json:"agents"`
}

// Totals are one agent's figures. Calls counts its side calls too. RunMS is its running time,
// the gaps between its runs left out; for the main agent that is its turns' clock.
type Totals struct {
	Calls     int       `json:"calls"`
	ToolCalls int       `json:"tool_calls"`
	Failed    int       `json:"failed"`
	RunMS     int64     `json:"run_ms"`
	ModelMS   int64     `json:"model_ms"`
	ToolMS    int64     `json:"tool_ms"`
	Tokens    TokenLine `json:"tokens"`
}

// Agent is one sub-agent of the session.
type Agent struct {
	ID     string   `json:"id"`
	Hash   string   `json:"hash"`
	Name   string   `json:"name"`
	Type   string   `json:"type,omitempty"`
	Models []string `json:"models,omitempty"`
	Parent string   `json:"parent,omitempty"` // the agent that started it; "" is the main agent
	Depth  int      `json:"depth"`            // 0 for one the main agent started
	// Guessed: no call of it carried its id, so today's text rules placed them.
	Guessed bool `json:"guessed,omitempty"`
	// ToolID is the Agent call that started it, Turn the turn that call is in.
	ToolID    string     `json:"tool_id,omitempty"`
	Turn      int        `json:"turn,omitempty"`
	State     Mark       `json:"state"`
	From      string     `json:"from"`
	To        string     `json:"to"`
	Totals    Totals     `json:"totals"`
	Runs      []Run      `json:"runs"`
	HookTools []ToolLine `json:"hook_tools,omitempty"` // tool calls only the hooks saw
}

// The run kinds.
const (
	RunTask    = "task"    // the task it was started with
	RunMessage = "message" // a message it was sent later
)

// Run is one stretch of a sub-agent's work: its task, or a later message to it.
type Run struct {
	N         int    `json:"n"`
	Kind      string `json:"kind"`
	Turn      int    `json:"turn,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
	OffsetMS  int64  `json:"offset_ms"` // from the session's start
	RunMS     int64  `json:"run_ms"`
	ModelMS   int64  `json:"model_ms"`
	ToolMS    int64  `json:"tool_ms"`
	Calls     int    `json:"calls"` // side calls left out
	ToolCalls int    `json:"tool_calls"`
	Failed    int    `json:"failed"`
	Prompt    string `json:"prompt,omitempty"`
	Answer    string `json:"answer,omitempty"`
	// PromptOmitted and AnswerOmitted are the bytes cut off the two; the stored call has all.
	PromptOmitted int    `json:"prompt_omitted_bytes,omitempty"`
	AnswerOmitted int    `json:"answer_omitted_bytes,omitempty"`
	Steps         []Step `json:"steps,omitempty"`
}

// Spawned is the sub-agent an Agent call started, on the call's line.
type Spawned struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Model     string         `json:"model,omitempty"`
	Calls     int            `json:"calls"`
	ToolCalls int            `json:"tool_calls"`
	RunMS     int64          `json:"run_ms"`
	State     Mark           `json:"state"`
	Cost      cost.TotalJSON `json:"cost"`
}

// The kinds of Read.
const (
	ReadReport  = "report"
	ReadMessage = "message"
)

// Read is a report or a message a model call was given: from a sub-agent, or the notice of a
// finished background command (Agent "").
type Read struct {
	Kind  string `json:"kind"`
	Agent string `json:"agent"`
	Name  string `json:"name"`
	Text  string `json:"text"`
}

// The turn figures, and the most a turn may hold and still be drawn as boxes.
const (
	FigureBoxes   = "boxes"
	FigureList    = "list"
	figureMaxCall = 5
	figureMaxBox  = 12
)

// TurnCounts are a turn's chips (017 AC14); Calls counts its model calls, sub-agents'
// included.
type TurnCounts struct {
	Calls    int `json:"calls"`
	Tools    int `json:"tools,omitempty"`
	Changed  int `json:"changed"`
	Read     int `json:"read"`
	Searched int `json:"searched"`
	Sites    int `json:"sites"`
	Failed   int `json:"failed"`
}

// Step is one model call in a turn (AC7).
type Step struct {
	N            int          `json:"n"`
	ExchangeID   string       `json:"exchange_id"`
	At           string       `json:"at"`
	DurMS        int64        `json:"dur_ms"`
	Did          string       `json:"did"`
	Errored      bool         `json:"errored,omitempty"`
	Status       string       `json:"status,omitempty"`
	Thinking     bool         `json:"thinking,omitempty"`
	Agent        string       `json:"agent,omitempty"`
	Reads        []Read       `json:"reads,omitempty"`
	Tools        []ToolLine   `json:"tools,omitempty"`
	Several      []EffectLine `json:"several,omitempty"`
	SeveralNames []string     `json:"several_names,omitempty"`
	// Origin is where the call comes from, "" for one the proxy captured.
	Origin string `json:"origin,omitempty"`
	ownErr bool   // the gateway made the error, so countTurn counts it
}

// ToolLine is one tool call as a line (AC5).
type ToolLine struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	State      Mark         `json:"state"`
	Chip       string       `json:"chip,omitempty"`
	Kind       string       `json:"kind,omitempty"`
	Summary    string       `json:"summary,omitempty"`
	FullPath   string       `json:"full_path,omitempty"`
	Added      int          `json:"added"`
	Removed    int          `json:"removed"`
	DurMS      *int64       `json:"dur_ms"`
	Approx     bool         `json:"approx,omitempty"`
	FirstError string       `json:"first_error,omitempty"`
	CallN      int          `json:"call_n,omitempty"`
	Agent      string       `json:"agent,omitempty"`
	Short      string       `json:"short,omitempty"`
	Turn       int          `json:"turn,omitempty"`
	Effects    []EffectLine `json:"effects,omitempty"`
	// Spawned is the sub-agent this Agent call started. Sub is set in its place by the old
	// grouping only (ViewInput.OldGrouping).
	Spawned *Spawned  `json:"spawned,omitempty"`
	Sub     *SubAgent `json:"sub,omitempty"`
}

// SubAgent is the sub-agent an agent tool call spawned: its model and tool calls.
type SubAgent struct {
	Label string `json:"label"`
	Calls int    `json:"calls"`
	Steps []Step `json:"steps,omitempty"`
}

// EffectLine is one effect as a line (AC6).
type EffectLine struct {
	ID         int64    `json:"id"`
	Kind       string   `json:"kind,omitempty"` // change, read, search, net
	At         string   `json:"at"`
	What       Mark     `json:"what"`
	Path       string   `json:"path,omitempty"`
	FullPath   string   `json:"full_path,omitempty"`
	Change     string   `json:"change,omitempty"`
	Size       *int64   `json:"size,omitempty"`
	Added      int      `json:"added"`
	Removed    int      `json:"removed"`
	NoCopy     bool     `json:"no_copy,omitempty"`
	HasDiff    bool     `json:"has_diff,omitempty"`
	HasCopy    bool     `json:"has_copy,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Host       string   `json:"host,omitempty"`
	Port       int      `json:"port,omitempty"`
	Up         int64    `json:"up,omitempty"`
	Down       int64    `json:"down,omitempty"`
	DurMS      *int64   `json:"dur_ms,omitempty"`
	Outcome    string   `json:"outcome,omitempty"`
	Label      string   `json:"label,omitempty"`
	Mark       *Mark    `json:"mark,omitempty"`
	Tool       string   `json:"tool,omitempty"`
	Agent      string   `json:"agent,omitempty"` // the sub-agent whose tool made it, by name
	By         string   `json:"by,omitempty"`
	Why        string   `json:"why,omitempty"`
	During     string   `json:"during,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Turn       int      `json:"turn,omitempty"`
	Where      string   `json:"where,omitempty"`
}

// Between is an edit seen between two turns (AC8, D9).
type Between struct {
	After   int          `json:"after"`
	At      string       `json:"at"`
	Title   string       `json:"title"`
	Text    string       `json:"text"`
	Effects []EffectLine `json:"effects,omitempty"`
}

// FilesList is the Files tab (AC9).
type FilesList struct {
	Changed  []FileItem   `json:"changed"`
	Read     []ReadItem   `json:"read"`
	Searches []SearchItem `json:"searches"`
	// ByTurn is Changed again, split by where each change happened, oldest first: a file
	// changed in two turns is in both groups, each with only that turn's changes (027 C5)
	ByTurn   []FileGroup `json:"by_turn"`
	Coverage string      `json:"coverage"`
	Empty    string      `json:"empty,omitempty"`
	// Unwatched are the session's folders the file sensor gave up on as too big to watch
	// (spec 052 AC21). The API fills it at request time from the running sensor; a stored
	// or cached view never carries it.
	Unwatched []string `json:"unwatched,omitempty"`
}

// FileGroup is the files changed in one turn, or between two turns.
type FileGroup struct {
	Label string     `json:"label"` // "Turn 3", "Between turns 2 and 3", "Outside any turn"
	Turn  int        `json:"turn,omitempty"`
	Files []FileItem `json:"files"`
}

// FileItem is one changed path with all its changes.
type FileItem struct {
	Path     string       `json:"path"`
	FullPath string       `json:"full_path"`
	Added    int          `json:"added"`
	Removed  int          `json:"removed"`
	Lines    bool         `json:"lines"` // Added and Removed are known
	Last     EffectLine   `json:"last"`
	Changes  []EffectLine `json:"changes"`
	Reads    []EffectLine `json:"reads"`
}

// ReadItem is one file read, once however often.
type ReadItem struct {
	Path     string       `json:"path"`
	FullPath string       `json:"full_path"`
	Count    int          `json:"count"`
	Where    string       `json:"where,omitempty"`
	Reads    []EffectLine `json:"reads"`
}

// SearchItem is one search tool call.
type SearchItem struct {
	ToolID  string `json:"tool_id"`
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	Where   string `json:"where,omitempty"`
	Agent   string `json:"agent,omitempty"`
}

// CommandsList is the Commands tab: every shell command in order.
type CommandsList struct {
	Items []CommandItem `json:"items"`
	// Yours are the "!" commands the user ran themselves.
	Yours    []YourCommand `json:"yours,omitempty"`
	Coverage string        `json:"coverage"`
	Empty    string        `json:"empty,omitempty"`
}

// YourCommand is one "!" command in the Commands tab.
type YourCommand struct {
	Turn   int    `json:"turn"`
	Text   string `json:"text"`
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
}

// CommandItem is one shell command.
type CommandItem struct {
	ToolID    string `json:"tool_id"`
	Summary   string `json:"summary,omitempty"`
	State     Mark   `json:"state"`
	Chip      string `json:"chip,omitempty"`
	Turn      int    `json:"turn,omitempty"`
	DurMS     *int64 `json:"dur_ms"`
	Approx    bool   `json:"approx,omitempty"`
	Did       string `json:"did"`
	HooksOnly bool   `json:"hooks_only,omitempty"`
}

// SitesList is the Sites tab.
type SitesList struct {
	Items      []SiteItem      `json:"items"`
	Coverage   string          `json:"coverage"`
	Empty      string          `json:"empty,omitempty"`
	Unassigned *UnassignedNote `json:"unassigned,omitempty"`
}

// SiteItem is one host with its connections.
type SiteItem struct {
	Host        string       `json:"host"`
	Port        int          `json:"port"`
	Connections int          `json:"connections"`
	Up          int64        `json:"up"`
	Down        int64        `json:"down"`
	Where       string       `json:"where,omitempty"`
	Who         string       `json:"who"`
	Harness     bool         `json:"harness"`
	Conns       []EffectLine `json:"conns"`
}

// UnassignedNote names the unassigned connections seen while the session ran.
type UnassignedNote struct {
	Count int    `json:"count"`
	Host  string `json:"host"`
	At    string `json:"at"`
	Label string `json:"label"`
}

// ContextView is the Context tab (AC10).
type ContextView struct {
	Now      *int64      `json:"now"`
	First    *int64      `json:"first"`
	Growth   *int64      `json:"growth"`
	Peak     int64       `json:"peak"`
	Main     []CtxRow    `json:"main"`
	Subs     []CtxThread `json:"subs"`
	Coverage string      `json:"coverage"`
	Note     string      `json:"note,omitempty"`
}

// CtxThread is one sub-agent's own context rows.
type CtxThread struct {
	Label string   `json:"label"`
	Rows  []CtxRow `json:"rows"`
}

// CtxRow is one call's context and what it added since the previous call of its thread.
type CtxRow struct {
	N          int    `json:"n"`
	ExchangeID string `json:"exchange_id"`
	Turn       int    `json:"turn,omitempty"`
	Ctx        *int64 `json:"ctx"`
	Delta      *int64 `json:"delta"`
	Why        string `json:"why,omitempty"`
}
