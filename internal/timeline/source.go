package timeline

import (
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// SourceWords is optional on ViewRules: what a page says of a session that did not run in a
// terminal. The words name the client, so its profile owns them.
type SourceWords interface {
	// SourceNote says where the answers of such a session come from and what is not recorded.
	SourceNote(source string) string
	// SourceTrouble says why answers and cost are missing, "" when they are not: state is one
	// of the store's Read states and version the client version its file names.
	SourceTrouble(source, state, version string) string
	// RebuiltNote says that a call's bodies were put together from the session file.
	RebuiltNote(requestStored bool) string
}

// ReplyReader is optional on ViewRules: the text of the last reply in a stored turn-end hook
// payload.
type ReplyReader interface {
	HarnessFiles(payload []byte) core.HarnessFiles
}

// SessionOrigin is where a session ran, on its page. The zero value is a terminal.
type SessionOrigin struct {
	Source        string `json:"source,omitempty"`         // core.SourceApp
	ClientVersion string `json:"client_version,omitempty"` // as the session file names it
	Note          string `json:"source_note,omitempty"`
	Trouble       string `json:"source_trouble,omitempty"`
}

// OriginNote says that a call's bodies did not pass through the proxy; "" for one that did.
func OriginNote(rules any, ex store.ExchangeRow) string {
	if w, ok := rules.(SourceWords); ok && ex.Origin == string(core.OriginSessionFile) {
		return w.RebuiltNote(ex.RequestBody != "")
	}
	return ""
}

func (b *builder) origin() SessionOrigin {
	s := b.in.Source
	if s.Source == "" {
		return SessionOrigin{}
	}
	o := SessionOrigin{Source: s.Source, ClientVersion: s.ClientVersion}
	if w, ok := b.in.Rules.(SourceWords); ok {
		o.Note, o.Trouble = w.SourceNote(s.Source), w.SourceTrouble(s.Source, s.ReadState, s.ClientVersion)
	}
	return o
}

// originOf is a call's origin as the view names it: "" for one the proxy captured, so such a
// view is as it was before there was another.
func (b *builder) originOf(id string) string {
	if o := b.in.Exchanges[id].Origin; o == string(core.OriginSessionFile) {
		return o
	}
	return ""
}

// fromFile says whether the session's calls come from its file, which is read after the hooks
// have come: what only a hook has seen so far is then nothing odd.
func (b *builder) fromFile() bool { return b.in.Source.Source != "" }

// hookChip is the chip of a tool call only hooks have seen, in a session whose calls come from
// its file: what its hooks say of it.
func hookChip(e *Entry) string {
	switch {
	case e.HookOutcome == OutcomeSucceeded:
		return ChipOK
	case e.HookOutcome == OutcomeFailed:
		return ChipFailed
	case e.HookReason != "":
		return ChipNotRun
	}
	return ChipPending
}

// hookReply gives a turn whose last call is not in the store the text its turn-end hook has:
// the session's file can lag behind, or be one the gateway cannot read. The call takes its
// place once it is there.
func (b *builder) hookReply(vt *vturn) {
	r, ok := b.in.Rules.(ReplyReader)
	if !ok || !b.fromFile() || vt.t.AnswerCall != 0 || vt.t.N == 0 {
		return
	}
	var until int64
	for i, t := range b.turns {
		if t == vt && i+1 < len(b.turns) {
			until = b.turns[i+1].at
		}
	}
	for _, h := range sortHooks(b.in.Hooks) {
		p := core.HarnessPhase(h.Phase)
		if h.ReceivedAt < vt.at || until != 0 && h.ReceivedAt >= until || p != core.PhaseTurnEnd && p != core.PhaseTurnFailed {
			continue
		}
		vt.t.End = nil
		if p == core.PhaseTurnFailed {
			vt.t.End = &Mark{"✗", "ended by error"}
		}
		if text := strings.TrimSpace(r.HarnessFiles(b.content(h.PayloadHash)).Reply); text != "" {
			vt.t.Answer, _ = cut(text, b.in.textLimit())
			vt.t.AnswerSource = AnswerFromHook
		}
	}
}
