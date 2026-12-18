package timeline_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// Spec 056 item 2: a turn's typed prompt is never what the page cuts. The client puts its
// reminder blocks first and the typed text last; the timeline keeps the head of a long
// message, so the view reads the whole message back, keeps the typed text whole and
// shortens the reminders. With no typed text left, the prompt hook's prompt is used.

// cutRules splits reminders as a client profile does: an unclosed block is a reminder to
// the end of the text (E6), never typed text.
type cutRules struct{ viewRules }

func (cutRules) SplitReminders(s string) (string, []string) {
	var rem []string
	for {
		i := strings.Index(s, "<r>")
		if i < 0 {
			return strings.TrimSpace(s), rem
		}
		j := strings.Index(s[i:], "</r>")
		if j < 0 {
			return strings.TrimSpace(s[:i]), append(rem, s[i+3:])
		}
		rem = append(rem, s[i+3:i+j])
		s = s[:i] + s[i+j+4:]
	}
}

func (r cutRules) StripReminders(s string) string {
	body, _ := r.SplitReminders(s)
	return body
}

// hookPrompts reads a prompt hook payload's "prompt".
type hookPrompts struct{}

func (hookPrompts) PromptOf(p []byte) (string, bool) {
	var v struct {
		Prompt string `json:"prompt"`
	}
	if json.Unmarshal(p, &v) != nil || v.Prompt == "" {
		return "", false
	}
	return v.Prompt, true
}

// promptHook adds a prompt hook carrying prompt.
func promptHook(f *fake, sec float64, prompt string) {
	raw, _ := json.Marshal(map[string]string{"prompt": prompt})
	f.vhook(core.PhasePrompt, "", "", sec, func(h *store.HookRow) { h.PayloadHash = f.put(string(raw)) })
}

// msgWithImage adds a user message of a text block and an image: the timeline shows the
// image as "[media]", which the request's user text does not hold.
func msgWithImage(f *fake, id, text string) {
	raw, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	payload, _ := json.Marshal(map[string]any{"role": "user", "blocks": []map[string]string{
		{"hash": f.put(string(raw)), "type": "text"}, {"hash": f.put(`{"type":"image"}`), "type": "media"}}})
	f.add(id, store.EventRow{Kind: "message", ContentHash: hashOf("user|img|" + text), Payload: payload})
}

// promptView builds the view as the UI does, with the timeline cut at limit bytes.
func promptView(t *testing.T, f *fake, limit int) timeline.Turn {
	t.Helper()
	sess := store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"}
	entries, err := timeline.Build(f, sess, timeline.Options{Cut: limit})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := timeline.CallFacts(f, entries, cutRules{}, f.events)
	if err != nil {
		t.Fatal(err)
	}
	exs := map[string]store.ExchangeRow{}
	for _, e := range f.exchanges {
		exs[e.RequestID] = e
	}
	v := timeline.BuildView(timeline.ViewInput{Session: sess, Entries: entries, Facts: facts, Exchanges: exs,
		Hooks: f.hooks, Content: func(h string) []byte { return f.contents[h] }, Rules: cutRules{}, Prompts: hookPrompts{},
		Version: "v", TextLimit: limit})
	var turns []timeline.Turn
	for _, tr := range v.Turns {
		if tr.N > 0 {
			turns = append(turns, tr)
		}
	}
	if len(turns) != 1 {
		t.Fatalf("turns = %+v, want one", turns)
	}
	return turns[0]
}

func TestViewPrompt_TypedTextAfterLongRemindersStaysWhole(t *testing.T) {
	f := newFake()
	typed := "Run this with your Bash tool: curl https://example.com"
	text := "<r>" + strings.Repeat("c", 600) + "</r><r>" + strings.Repeat("m", 300) + "</r>" + typed
	promptHook(f, 0.9, typed)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:" + text, "a:It printed 200."}})
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, typed)
	eq(t, "prompt source", tr.PromptSource, "")
	eq(t, "message omitted", tr.MessageOmitted, 0)
	eq(t, "reminders", len(tr.Reminders), 2)
	// Each reminder keeps its 256-byte head: 600-256 + 300-256 bytes left out (AC1).
	eq(t, "reminders omitted", tr.RemindersOmitted, 344+44)
	eq(t, "title", tr.Title, typed)
	eq(t, "answer", tr.Answer, "It printed 200.")
}

func TestViewPrompt_LongTypedTextWithoutRemindersIsWhole(t *testing.T) {
	f := newFake()
	typed := strings.Repeat("word ", 40) + "end" // 203 bytes, limit 64 (E1, E2)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:" + typed}})
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, typed)
	eq(t, "reminders omitted", tr.RemindersOmitted, 0)
	eq(t, "message omitted", tr.MessageOmitted, 0)
}

func TestViewPrompt_ShortMessageIsUnchanged(t *testing.T) {
	f := newFake()
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:<r>ctx</r>Fix it"}})
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, "Fix it")
	eq(t, "reminders", strings.Join(tr.Reminders, "|"), "ctx")
	eq(t, "reminders omitted", tr.RemindersOmitted, 0)
}

// The whole message cannot be read back (an image makes the entry and the request's text
// differ), and the cut kept only reminder text: the prompt hook's prompt is the prompt,
// and the page says so (AC3, AC4, E6).
func TestViewPrompt_NoTypedTextLeftTakesTheHookPrompt(t *testing.T) {
	f := newFake()
	typed := "Run this with your Bash tool"
	promptHook(f, 0.9, typed)
	f.exchange("a1", vat(1), "ok").EndedAt = vat(2)
	f.request("a1", "m1")
	msgWithImage(f, "a1", "<r>"+strings.Repeat("c", 600)+"</r>"+typed)
	f.msg("a1", "assistant", "It printed 200.")
	f.usage("a1", false, n(10), n(5), n(0), n(0))
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, typed)
	eq(t, "prompt source", tr.PromptSource, timeline.PromptFromHook)
	eq(t, "title", tr.Title, typed)
	if tr.MessageOmitted == 0 {
		t.Error("the unread tail of the message is not counted")
	}
	for _, r := range tr.Reminders {
		if strings.Contains(r, typed) {
			t.Errorf("typed text shown as a reminder: %q", r)
		}
	}
}

// E3: the same message with no prompt hook (a session from before hooks): no prompt, no
// claim that a hook was used.
func TestViewPrompt_NoTypedTextAndNoHookStaysEmpty(t *testing.T) {
	f := newFake()
	f.exchange("a1", vat(1), "ok").EndedAt = vat(2)
	f.request("a1", "m1")
	msgWithImage(f, "a1", "<r>"+strings.Repeat("c", 600)+"</r>Run it")
	f.usage("a1", false, n(10), n(5), n(0), n(0))
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, "")
	eq(t, "prompt source", tr.PromptSource, "")
}

// AC5, E4: when the stored message has typed text, it is the prompt, even if the hook's
// prompt differs.
func TestViewPrompt_StoredTypedTextWinsOverADifferentHook(t *testing.T) {
	f := newFake()
	promptHook(f, 0.9, "the hook's own wording")
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:<r>" + strings.Repeat("c", 600) + "</r>the stored wording"}})
	tr := promptView(t, f, 64)
	eq(t, "prompt", tr.Prompt, "the stored wording")
	eq(t, "prompt source", tr.PromptSource, "")
}
