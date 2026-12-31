package claudecode

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
)

// The session file Claude Code writes, <config folder>/projects/<project>/<session>.jsonl, one
// JSON object to a line. Anthropic does not document it: docs/clients/claude-desktop.md lists
// the lines and fields read here and the versions they were tested with, and
// specs/076-code-tab/research.md has the proof of how a request is put together.
const (
	projectsDir   = "projects"
	subagentsDir  = "subagents"
	agentFileHead = "agent-"
	sessionExt    = ".jsonl"

	// messagesProtocol and messagesPath are the protocol and the path of Claude Code's calls.
	messagesProtocol = "anthropic"
	messagesPath     = "/v1/messages"

	stopTool = "tool_use" // why a reply stopped that calls a tool

	syntheticModel = "<synthetic>" // a reply Claude Code wrote itself
)

// Why a call has no request. The page shows these words.
const (
	missingRef    = "the session file does not say which request this call answered"
	missingLine   = "the request's own line is not in the session file"
	missingPiece  = "a part of the request is not in the session file"
	missingFailed = "the session file does not say which request failed"
)

// ConfigDirEnv names another config folder than ~/.claude.
const ConfigDirEnv = "CLAUDE_CONFIG_DIR"

// DefaultConfigDir is the config folder when ConfigDirEnv is not set.
func DefaultConfigDir(home string) string { return filepath.Join(home, ".claude") }

// SessionRoots are the folders session files are read from: projects/ below every Claude
// config folder in dirs.
func SessionRoots(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if filepath.IsAbs(d) {
			out = append(out, filepath.Join(d, projectsDir))
		}
	}
	return out
}

// SessionFormat reads Claude Code's session files.
type SessionFormat struct{}

var _ sessionfile.Format = SessionFormat{}

func agentFile(session, agent string) string {
	return filepath.Join(strings.TrimSuffix(session, sessionExt), subagentsDir, agentFileHead+agent+sessionExt)
}

// Owns implements sessionfile.Format: a session's file has its id as its name, and the files
// of its subagents are in a folder with that name.
func (SessionFormat) Owns(path, session, agent string) bool {
	if session == "" || filepath.Base(session) != session || filepath.Base(agent) != agent && agent != "" {
		return false
	}
	if agent == "" {
		return filepath.Base(path) == session+sessionExt
	}
	dir := filepath.Dir(path)
	return filepath.Base(path) == agentFileHead+agent+sessionExt && filepath.Base(dir) == subagentsDir &&
		filepath.Base(filepath.Dir(dir)) == session
}

// globMeta are the characters filepath.Glob gives a meaning.
var globMeta = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// Patterns implements sessionfile.Format: the first folder below a root is a project's.
func (SessionFormat) Patterns(session string) (main, agents string) {
	name := globMeta.Replace(filepath.Base(session))
	return filepath.Join("*", name+sessionExt), filepath.Join("*", name, subagentsDir, agentFileHead+"*"+sessionExt)
}

// AgentID implements sessionfile.Format.
func (SessionFormat) AgentID(path string) string {
	name, ok := strings.CutPrefix(filepath.Base(path), agentFileHead)
	if !ok {
		return ""
	}
	name, ok = strings.CutSuffix(name, sessionExt)
	if !ok {
		return ""
	}
	return name
}

// NewParser implements sessionfile.Format.
func (SessionFormat) NewParser(agent string) sessionfile.Parser {
	return &fileParser{agent: agent, shapes: map[pieceHash]span{}, messages: map[pieceHash]piece{},
		requests: map[string]*fileRequest{}, open: map[string]*reply{}, done: map[string]bool{}}
}

// span is where a line lies in the file.
type span struct {
	off int64
	n   int
}

// piece is where a message is: a line of its own (blob), one user line or several, or the lines of a
// reply.
type piece struct {
	kind  pieceKind
	spans []span
}

type pieceKind uint8

const (
	pieceBlob     pieceKind = iota
	pieceUser               // the line's message as it is
	pieceUserText           // the line's text as one text block
	pieceReply              // the reply's lines joined, with the tool inputs as they were sent
	pieceReplyRaw           // the same with the inputs of the lines themselves
	pieceResults            // the tool results of several user lines, as one message
)

// fileRequest is an api-request line without its text.
type fileRequest struct {
	at     span
	shape  pieceHash
	base   string
	keep   int
	tail   []pieceHash
	start  time.Time
	source string
}

// reply is one message of the model: the lines with its id.
type reply struct {
	id         string
	spans      []span
	agent, ref string
	last       time.Time
	take       bool // a call of the app, not read before
	bad        bool // a line of it could not be understood
	failed     *failure
	text       string // its text without white space
	// stop is why the model stopped, "" while it is not known, and lastBlock the type of the
	// newest block. tools are the tool calls so far, and endsTurn is set when the result of one
	// says that it ends the turn.
	stop, lastBlock string
	tools           map[string]bool
	endsTurn        bool
	began           time.Time // when the line it answers was written, else its own first line
	// The content so far, as the lines have it and with each tool input as the model sent it;
	// dropped once the reply is whole.
	blocks, wire []json.RawMessage
}

// failure is a call the provider or the network failed, as Claude Code's own line tells it.
type failure struct {
	status     int
	kind, text string
}

type fileParser struct {
	agent    string
	shapes   map[pieceHash]span
	messages map[pieceHash]piece
	requests map[string]*fileRequest
	open     map[string]*reply // replies whose lines may still come, by message id
	order    []*reply          // the open ones, oldest first
	finished []*reply
	done     map[string]bool // message ids that were closed: a late line of one is left alone
	seen     sessionfile.Seen
	// turn holds the new replies since a turn last ended, oldest first.
	turn []*reply
	// notUnderstood is where the first reply begins that could not be read as a call.
	notUnderstood *int64
	// asked is the time of the newest user line: what the next reply answers.
	asked time.Time
	// results are the lines of tool results since the newest reply began, and resultBlocks their
	// blocks: the next request can send them as one message, which then has no line of its own.
	results      []span
	resultBlocks []json.RawMessage
	// working is set while the newest line of the conversation is one that another follows.
	working bool
}

// fileLine is every field read of a line, whatever its type.
type fileLine struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	Version    string          `json:"version"`
	Entrypoint string          `json:"entrypoint"`
	AgentID    string          `json:"agentId"`
	EndsTurn   bool            `json:"toolEndsTurn"`
	Message    json.RawMessage `json:"message"`
	// assistant
	RequestRef  string                     `json:"requestRef"`
	WireInputs  map[string]json.RawMessage `json:"wireToolInputs"`
	IsAPIError  bool                       `json:"isApiErrorMessage"`
	ErrorStatus *int                       `json:"apiErrorStatus"`
	ErrorType   string                     `json:"apiErrorType"`
	ErrorParams struct {
		ServerMessage string `json:"server_message"`
	} `json:"apiErrorParams"`
	// api-request-shape, api-request-blob
	ShapeHash string          `json:"shapeHash"`
	Shape     json.RawMessage `json:"shape"`
	Hash      string          `json:"hash"`
	// api-request
	ID           string          `json:"id"`
	QuerySource  string          `json:"querySource"`
	Params       json.RawMessage `json:"params"`
	Base         string          `json:"base"`
	Keep         int             `json:"keep"`
	Tail         []string        `json:"tail"`
	CacheControl []struct {
		Path  []any           `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"cacheControl"`
}

// replyHead is what a reply's line must have to be a call.
type replyHead struct {
	ID         string          `json:"id"`
	Model      string          `json:"model"`
	Role       string          `json:"role"`
	StopReason string          `json:"stop_reason"`
	Content    json.RawMessage `json:"content"`
	Usage      *struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
	} `json:"usage"`
}

// Line implements sessionfile.Parser.
func (p *fileParser) Line(off int64, line []byte, old bool) {
	if skipSpace(line, 0) == len(line) {
		return
	}
	p.seen.Lines++
	var l fileLine
	if !json.Valid(line) {
		// Cut short, as after a crash: like a line that is not there, unless it was a reply.
		if !old && bytes.Contains(line, []byte(`"assistant"`)) {
			p.unknown(off)
		}
		return
	}
	// A field of another type than expected leaves the rest readable; what a call needs is
	// checked where it is used.
	err := json.Unmarshal(line, &l)
	at := span{off, len(line)}
	switch l.Type {
	case "api-request-shape":
		if h, ok := parseHash(l.ShapeHash); ok {
			p.shapes[h] = at
		}
	case "api-request-blob":
		if h, ok := parseHash(l.Hash); ok {
			p.messages[h] = piece{pieceBlob, []span{at}}
		}
	case "api-request":
		if err == nil {
			p.request(at, &l)
		}
	case "user":
		p.user(at, &l)
	case "assistant":
		if l.Entrypoint == appEntrypoint && l.Version != "" {
			p.seen.Version = l.Version
		}
		p.assistant(at, &l, err != nil, old)
	}
}

// Skipped implements sessionfile.Parser. A line that long is a piece that is missing.
func (p *fileParser) Skipped(int64) { p.seen.Lines++ }

func parseHash(s string) (h pieceHash, ok bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(h) {
		return h, false
	}
	return pieceHash(b), true
}

func (p *fileParser) addMessage(kind pieceKind, spans []span, message json.RawMessage) {
	h, err := hashOf(message)
	if err != nil {
		return
	}
	if _, ok := p.messages[h]; !ok {
		p.messages[h] = piece{kind, spans}
	}
}

func (p *fileParser) request(at span, l *fileLine) {
	shape, ok := parseHash(l.ShapeHash)
	start, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if !ok || err != nil || l.ID == "" || l.Keep < 0 {
		return
	}
	r := &fileRequest{at: at, shape: shape, base: l.Base, keep: l.Keep, start: start, source: l.QuerySource}
	for _, t := range l.Tail {
		h, ok := parseHash(t)
		if !ok {
			return
		}
		r.tail = append(r.tail, h)
	}
	p.requests[l.ID] = r
	if len(p.results) > 1 {
		p.addMessage(pieceResults, p.results, resultMessage(p.resultBlocks))
	}
	// The reply this request builds on is whole, and so is the one before it from the same
	// source: a client sends one call of a conversation at a time.
	for _, o := range slices.Clone(p.order) {
		if o.ref != "" && o.ref == l.Base || p.sameSource(o.ref, l.ID) {
			p.finish(o)
		}
	}
}

// sameSource says whether two requests belong to one line of calls; one that is not known does.
func (p *fileParser) sameSource(a, b string) bool {
	ra, rb := p.requests[a], p.requests[b]
	return ra == nil || rb == nil || ra.source == rb.source
}

// userMessage is a user line's message as it was sent: only its role and its content.
func userMessage(message json.RawMessage, asText bool) (json.RawMessage, bool) {
	ms, _ := members(message)
	content := memberOf(ms, "content")
	if content == nil {
		return nil, false
	}
	if asText {
		if content[0] != '"' {
			return nil, false
		}
		content = slices.Concat([]byte(`[{"type":"text","text":`), content, []byte(`}]`))
	}
	return slices.Concat([]byte(`{"role":"user","content":`), content, []byte(`}`)), true
}

// resultBlocks are the blocks of a user line that holds nothing but tool results.
func resultBlocks(message json.RawMessage) []json.RawMessage {
	ms, _ := members(message)
	blocks, _ := elements(memberOf(ms, "content"))
	for _, b := range blocks {
		if blockType(b) != "tool_result" {
			return nil
		}
	}
	return blocks
}

func resultMessage(blocks []json.RawMessage) json.RawMessage {
	return slices.Concat([]byte(`{"role":"user","content":`), joinArray(blocks), []byte(`}`))
}

func (p *fileParser) user(at span, l *fileLine) {
	if blocks := resultBlocks(l.Message); len(blocks) > 0 {
		p.results, p.resultBlocks = append(p.results, at), append(p.resultBlocks, cloneAll(blocks)...)
	}
	if m, ok := userMessage(l.Message, false); ok {
		p.addMessage(pieceUser, []span{at}, m)
	}
	if m, ok := userMessage(l.Message, true); ok {
		p.addMessage(pieceUserText, []span{at}, m)
	}
	if when, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		p.asked = when
	}
	p.working = !l.EndsTurn
	if !l.EndsTurn {
		return
	}
	for _, id := range blockIDs(l.Message, "tool_result", "tool_use_id") {
		for _, o := range p.order {
			o.endsTurn = o.endsTurn || o.tools[id]
		}
	}
}

// blockIDs are the values of field in a message's blocks of one type.
func blockIDs(message json.RawMessage, kind, field string) []string {
	ms, _ := members(message)
	blocks, _ := elements(memberOf(ms, "content"))
	var out []string
	for _, b := range blocks {
		bm, _ := members(b)
		var is, id string
		_ = json.Unmarshal(memberOf(bm, "type"), &is)
		_ = json.Unmarshal(memberOf(bm, field), &id)
		if is == kind && id != "" {
			out = append(out, id)
		}
	}
	return out
}

// whole says whether the lines so far can be all of a reply: why it stopped is known, and its
// last block is what such a reply ends with.
func (o *reply) whole() bool {
	if o.stop == stopTool {
		return o.lastBlock == "tool_use"
	}
	return o.stop != "" && o.lastBlock != "" && o.lastBlock != "thinking" && o.lastBlock != "redacted_thinking"
}

// goesOn says that the reply stopped to use a tool whose result the model gets, so it ends no turn.
func (o *reply) goesOn() bool { return o.stop == stopTool && !o.endsTurn }

func (p *fileParser) assistant(at span, l *fileLine, broken, old bool) {
	var h replyHead
	if json.Unmarshal(l.Message, &h) != nil {
		broken = true
	}
	ours := l.Entrypoint == appEntrypoint
	if h.Model == syntheticModel {
		if l.IsAPIError && h.ID != "" && !p.done[h.ID] {
			p.failure(at, l, h, ours && !old, old)
		}
		return
	}
	_, isList := elements(h.Content)
	when, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if broken || err != nil || h.ID == "" || h.Model == "" || h.Role != "assistant" || !isList ||
		h.Usage == nil || h.Usage.Input == nil || h.Usage.Output == nil {
		if ours && !old || l.Entrypoint == "" {
			from := at.off
			if o := p.open[h.ID]; o != nil {
				from = o.spans[0].off
			}
			p.unknown(from)
		}
		if o := p.open[h.ID]; o != nil {
			o.bad = true
		}
		return
	}
	o := p.open[h.ID]
	if o == nil {
		if p.done[h.ID] {
			return
		}
		for _, before := range slices.Clone(p.order) { // another message follows: it is whole
			if p.sameSource(before.ref, l.RequestRef) {
				p.finish(before)
			}
		}
		o = &reply{id: h.ID, agent: p.agent, ref: l.RequestRef, take: ours && !old, tools: map[string]bool{}, began: p.asked}
		if l.AgentID != "" {
			o.agent = l.AgentID
		}
		p.results, p.resultBlocks = nil, nil // the old spans can be a piece's
		p.open[h.ID] = o
		p.order = append(p.order, o)
		p.seen.Calls++
		if !old {
			p.turn = append(p.turn, o)
		}
	}
	o.text += squeeze(replyText(h.Content))
	o.stop = h.StopReason
	for _, id := range blockIDs(l.Message, "tool_use", "id") {
		o.tools[id] = true
	}
	o.spans = append(o.spans, at)
	if o.began.IsZero() || o.began.After(when) {
		o.began = when
	}
	if when.After(o.last) {
		o.last = when
	}
	blocks, wire := replyBlocks(l)
	if n := len(blocks); n > 0 {
		o.lastBlock = blockType(blocks[n-1])
	}
	p.working = !o.whole() || o.goesOn()
	o.blocks, o.wire = append(o.blocks, cloneAll(blocks)...), append(o.wire, cloneAll(wire)...)
}

func (p *fileParser) unknown(off int64) {
	p.seen.Unknown = true
	if p.notUnderstood == nil || off < *p.notUnderstood {
		p.notUnderstood = &off
	}
}

// squeeze takes the white space out, so a text is found however its blocks were joined.
func squeeze(s string) string { return strings.Join(strings.Fields(s), "") }

func cloneAll(vs []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, len(vs))
	for i, v := range vs {
		out[i] = slices.Clone(v)
	}
	return out
}

func (p *fileParser) failure(at span, l *fileLine, h replyHead, take, old bool) {
	f := &failure{kind: l.ErrorType, text: l.ErrorParams.ServerMessage}
	if l.ErrorStatus != nil && *l.ErrorStatus >= 400 && *l.ErrorStatus <= 599 {
		f.status = *l.ErrorStatus
	}
	if f.text == "" {
		f.text = replyText(h.Content)
	}
	when, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return
	}
	o := &reply{id: h.ID, agent: p.agent, spans: []span{at}, last: when, take: take, failed: f, began: p.asked}
	if l.AgentID != "" {
		o.agent = l.AgentID
	}
	o.text = squeeze(replyText(h.Content))
	p.seen.Calls++
	if !old {
		p.turn = append(p.turn, o)
	}
	p.done[o.id] = true
	p.finished = append(p.finished, o)
	p.working = false
}

// finish closes a reply: its lines are all there.
func (p *fileParser) finish(o *reply) {
	delete(p.open, o.id)
	p.order = slices.DeleteFunc(p.order, func(x *reply) bool { return x == o })
	p.done[o.id] = true
	p.addMessage(pieceReply, o.spans, replyMessage(o.wire))
	p.addMessage(pieceReplyRaw, o.spans, replyMessage(o.blocks))
	o.blocks, o.wire = nil, nil
	if o.take && !o.bad {
		p.finished = append(p.finished, o)
	}
}

// EndTurn implements sessionfile.Parser.
func (p *fileParser) EndTurn(text string) bool {
	if text = squeeze(text); text == "" {
		return false
	}
	for i, end := range slices.Backward(p.turn) {
		if end.goesOn() || !strings.Contains(end.text, text) {
			continue
		}
		for _, o := range p.turn[:i+1] {
			if p.open[o.id] == o {
				p.finish(o)
			}
		}
		p.turn = slices.Clone(p.turn[i+1:])
		return true
	}
	return false
}

// Settle implements sessionfile.Parser.
func (p *fileParser) Settle(ended time.Time) {
	for _, o := range slices.Clone(p.order) {
		if o.whole() && (!o.goesOn() || !o.last.After(ended)) {
			p.finish(o)
		}
	}
}

// Working implements sessionfile.Parser.
func (p *fileParser) Working() bool { return p.working }

// Flush implements sessionfile.Parser.
func (p *fileParser) Flush(until time.Time) {
	for _, o := range slices.Clone(p.order) {
		if !o.last.After(until) {
			p.finish(o)
		}
	}
	if len(p.order) == 0 && !until.IsZero() {
		p.turn = nil
	}
}

// Waiting implements sessionfile.Parser.
func (p *fileParser) Waiting() (off int64, ok bool) {
	for _, list := range [][]*reply{p.finished, p.order} {
		for _, o := range list {
			if at := o.spans[0].off; !ok || at < off {
				off, ok = at, true
			}
		}
	}
	if at := p.notUnderstood; at != nil && (!ok || *at < off) {
		off, ok = *at, true
	}
	return off, ok
}

// Seen implements sessionfile.Parser.
func (p *fileParser) Seen() sessionfile.Seen { return p.seen }

// replyText is the text of a reply's text blocks, "" when it has none.
func replyText(content json.RawMessage) string {
	var blocks []struct{ Type, Text string }
	_ = json.Unmarshal(content, &blocks)
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
		}
	}
	return strings.Join(out, "\n")
}

// replyBlocks are the content blocks of one reply line, as the line has them and with each
// tool input as the model sent it.
func replyBlocks(l *fileLine) (blocks, wire []json.RawMessage) {
	ms, _ := members(l.Message)
	blocks, _ = elements(memberOf(ms, "content"))
	wire = slices.Clone(blocks)
	for i, raw := range blocks {
		bm, ok := members(raw)
		if !ok {
			continue
		}
		var kind, id string
		_ = json.Unmarshal(memberOf(bm, "type"), &kind)
		_ = json.Unmarshal(memberOf(bm, "id"), &id)
		if in, ok := l.WireInputs[id]; ok && kind == "tool_use" {
			wire[i] = joinObject(setField(bm, "input", in))
		}
	}
	return blocks, wire
}

func blockType(b json.RawMessage) (kind string) {
	bm, _ := members(b)
	_ = json.Unmarshal(memberOf(bm, "type"), &kind)
	return kind
}

func replyMessage(blocks []json.RawMessage) json.RawMessage {
	return slices.Concat([]byte(`{"role":"assistant","content":`), joinArray(blocks), []byte(`}`))
}

// Next implements sessionfile.Parser.
func (p *fileParser) Next(r io.ReaderAt) (sessionfile.Call, bool) {
	for len(p.finished) > 0 {
		o := p.finished[0]
		p.finished = p.finished[1:]
		if !o.take {
			continue
		}
		if c, ok := p.call(r, o); ok {
			return c, true
		}
		p.unknown(o.spans[0].off)
	}
	return sessionfile.Call{}, false
}

func (p *fileParser) call(r io.ReaderAt, o *reply) (sessionfile.Call, bool) {
	c := sessionfile.Call{Key: o.id, Protocol: messagesProtocol, Start: o.last, End: o.last,
		Agent: core.CallAgent{ID: o.agent}, Began: o.began}
	c.Parse = core.ParseInput{Method: http.MethodPost, Path: messagesPath}
	if f := o.failed; f != nil {
		c.Status, c.Missing = f.status, missingFailed
		body, err := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": f.kind, "message": f.text}})
		if err != nil {
			return c, false
		}
		c.Response = body
		c.Parse.Status, c.Parse.RequestBody, c.Parse.ResponseBody = f.status, []byte(`{}`), body
		return c, true
	}
	var model string
	var err error
	if c.Response, model, err = readReply(r, o.spans); err != nil {
		return c, false
	}
	req := p.requests[o.ref]
	switch {
	case o.ref == "":
		c.Missing = missingRef
	case req == nil:
		c.Missing = missingLine
	default:
		if !req.start.After(o.last) {
			c.Start, c.Began = req.start, req.start
		}
		if c.Request, err = p.build(r, req); err != nil {
			c.Request, c.Missing = nil, missingPiece
		}
	}
	c.Parse.Status, c.Parse.RequestBody, c.Parse.ResponseBody = http.StatusOK, c.Request, c.Response
	if c.Request == nil {
		// The reply names the model, and that is all the events of this request then have.
		if c.Parse.RequestBody, err = json.Marshal(map[string]string{"model": model}); err != nil {
			return c, false
		}
	}
	return c, true
}

func readSpan(r io.ReaderAt, at span) ([]byte, error) {
	b := make([]byte, at.n)
	if _, err := r.ReadAt(b, at.off); err != nil {
		return nil, err
	}
	if !json.Valid(b) {
		return nil, errPiece
	}
	return b, nil
}

func readLine(r io.ReaderAt, at span) (l fileLine, err error) {
	b, err := readSpan(r, at)
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(b, &l)
}

// readReply joins a reply's lines into the message the model sent: the last line's fields,
// which have the final usage, with the content of all of them.
func readReply(r io.ReaderAt, spans []span) (body []byte, model string, err error) {
	var content []json.RawMessage
	var last []member
	for _, at := range spans {
		l, err := readLine(r, at)
		if err != nil {
			return nil, "", err
		}
		_, wire := replyBlocks(&l)
		content = append(content, wire...)
		last, _ = members(l.Message)
	}
	_ = json.Unmarshal(memberOf(last, "model"), &model)
	return joinObject(setField(last, "content", joinArray(content))), model, nil
}

// maxRequest is how long the messages of a rebuilt request may be.
const maxRequest = 64 << 20

var errPiece = errors.New("a piece is missing or does not match its hash")

// messageList is the hashes of a request's messages: the first keep of its base's, then its tail.
func (p *fileParser) messageList(r *fileRequest) ([]pieceHash, error) {
	chain := []*fileRequest{r}
	for r.keep > 0 {
		if r = p.requests[r.base]; r == nil || len(chain) > len(p.requests) {
			return nil, errPiece
		}
		chain = append(chain, r)
	}
	var out []pieceHash
	for _, r := range slices.Backward(chain) {
		if r.keep > len(out) {
			return nil, errPiece
		}
		out = append(out[:r.keep], r.tail...)
	}
	return out, nil
}

// build puts a request together. Every piece is checked against the hash it is named by.
func (p *fileParser) build(r io.ReaderAt, req *fileRequest) ([]byte, error) {
	l, err := readLine(r, req.at)
	if err != nil {
		return nil, err
	}
	params, ok := members(l.Params)
	at, there := p.shapes[req.shape]
	if !ok || !there {
		return nil, errPiece
	}
	sl, err := readLine(r, at)
	if err != nil {
		return nil, err
	}
	if h, err := hashOf(sl.Shape); err != nil || h != req.shape {
		return nil, errPiece
	}
	list, err := p.messageList(req)
	if err != nil || len(list) == 0 {
		return nil, errPiece
	}
	// A hash can be named many times, so a small file can ask for a huge request.
	size := 0
	for _, h := range list {
		for _, at := range p.messages[h].spans {
			size += at.n
		}
		if size > maxRequest {
			return nil, errPiece
		}
	}
	messages := make([]json.RawMessage, len(list))
	for i, h := range list {
		if messages[i], err = p.message(r, h); err != nil {
			return nil, err
		}
	}
	shape, ok := members(sl.Shape)
	if !ok {
		return nil, errPiece
	}
	// The beta names are a header of the request, not a field of its body.
	body := slices.DeleteFunc(params, func(m member) bool { return m.key == "betas" })
	for _, m := range shape {
		body = setField(body, m.key, m.val)
	}
	out := joinObject(setField(body, "messages", joinArray(messages)))
	for _, c := range l.CacheControl {
		if len(c.Path) == 0 || !json.Valid(c.Value) {
			return nil, errPiece
		}
		if out, err = setCacheControl(out, c.Path, c.Value); err != nil {
			return nil, err
		}
	}
	if !json.Valid(out) {
		return nil, errPiece
	}
	return out, nil
}

func (p *fileParser) message(r io.ReaderAt, h pieceHash) (json.RawMessage, error) {
	pc, ok := p.messages[h]
	if !ok {
		return nil, errPiece
	}
	var out json.RawMessage
	var blocks []json.RawMessage
	for _, at := range pc.spans {
		l, err := readLine(r, at)
		if err != nil {
			return nil, err
		}
		switch pc.kind {
		case pieceBlob:
			out = l.Message
		case pieceUser, pieceUserText:
			if out, ok = userMessage(l.Message, pc.kind == pieceUserText); !ok {
				return nil, errPiece
			}
		case pieceReply, pieceReplyRaw:
			raw, wire := replyBlocks(&l)
			if pc.kind == pieceReply {
				raw = wire
			}
			blocks = append(blocks, raw...)
		case pieceResults:
			blocks = append(blocks, resultBlocks(l.Message)...)
		}
	}
	if pc.kind == pieceReply || pc.kind == pieceReplyRaw {
		out = replyMessage(blocks)
	}
	if pc.kind == pieceResults {
		out = resultMessage(blocks)
	}
	if got, err := hashOf(out); err != nil || got != h {
		return nil, errPiece
	}
	return out, nil
}

// setCacheControl puts value as the cache_control of the object at path in b. A path that
// leads nowhere is an error: the request would not be the one that was sent.
func setCacheControl(b json.RawMessage, path []any, value json.RawMessage) (json.RawMessage, error) {
	if len(path) == 0 {
		ms, ok := members(b)
		if !ok {
			return nil, errPiece
		}
		return joinObject(setField(ms, "cache_control", value)), nil
	}
	switch at := path[0].(type) {
	case string:
		ms, _ := members(b)
		child := memberOf(ms, at)
		if child == nil {
			return nil, errPiece
		}
		child, err := setCacheControl(child, path[1:], value)
		if err != nil {
			return nil, err
		}
		return joinObject(setField(ms, at, child)), nil
	case float64:
		vs, _ := elements(b)
		i, err := strconv.Atoi(strconv.FormatFloat(at, 'f', -1, 64))
		if err != nil || i < 0 || i >= len(vs) {
			return nil, errPiece
		}
		child, err := setCacheControl(vs[i], path[1:], value)
		if err != nil {
			return nil, err
		}
		vs = slices.Clone(vs)
		vs[i] = child
		return joinArray(vs), nil
	}
	return nil, errPiece
}
