package ui

import (
	"cmp"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/effects"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// maxUnassignedNoted is the most unassigned connections a view reads to name them.
const maxUnassignedNoted = 50

// ViewSettings is what a session view is built with beyond the store, shared by the API and
// the CLI, so a page and an export of the same session agree.
type ViewSettings struct {
	// Rules maps a client name to its rules.
	Rules map[string]ClientRules
	// Skew widens each tool call's span when effects are labelled (spec 015).
	Skew time.Duration
	// Secrets are the rules for secret files and values (spec 063); nil points out none.
	Secrets *secretscan.Rules
	// Accounts maps a client's configuration folder to the name the user gave it (spec 064).
	// It is applied when a view is served, never cached.
	Accounts map[string]string
	// OrgLabel makes a short label of the organisation a call's response headers name, by
	// the call's protocol; "" for none, and nil labels none.
	OrgLabel func(protocol string, response http.Header) string

	// oldGrouping builds the view as version 1 of the JSON export knows it. Only the export
	// sets it: such a view must reach no cache (spec 070 D4).
	oldGrouping bool
}

// buildOptions are the settings of this view's timeline build. A nil *secretscan.Rules becomes
// a nil interface, which is what "off" means there.
func (vd ViewSettings) buildOptions() buildOptions {
	o := buildOptions{cut: entryCut}
	if vd.Secrets != nil {
		o.secrets = vd.Secrets
	}
	return o
}

// orgLabels are the labels of the organisations a session's responses named, each once, in
// the order of the calls.
func (vd ViewSettings) orgLabels(bs builtSession) []string {
	if vd.OrgLabel == nil {
		return nil
	}
	exs := make([]store.ExchangeRow, 0, len(bs.byID))
	for _, ex := range bs.byID {
		exs = append(exs, ex)
	}
	slices.SortFunc(exs, func(a, b store.ExchangeRow) int {
		return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.RequestID, b.RequestID))
	})
	var out []string
	for _, ex := range exs {
		if l := vd.OrgLabel(ex.Protocol, ex.ResponseHeaders); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// sessionView builds one session's view (spec 016 AC1) from a timeline build: it reads the
// session's hook rows and effects, labels the effects (spec 015), names the unassigned
// connections seen while it ran, and hands everything to timeline.BuildView.
// viewReader is what a session view reads beyond its timeline build. *store.CtxReader
// satisfies it.
type viewReader interface {
	SessionSource(store.SessionIdent) (store.SessionSource, bool, error)
	SessionEffects(store.SessionIdent) ([]store.EffectRow, error)
	Content(hash string) ([]byte, error)
	UnassignedConnsBetween(from, to int64, limit int) ([]store.EffectRow, error)
}

func (vd ViewSettings) sessionView(c viewReader, who sessIdent, bs builtSession, hooks []store.HookRow, active bool, version string) (timeline.View, error) {
	v, _, err := vd.sessionViewChecked(c, who, bs, hooks, active, version)
	return v, err
}

// sessionViewChecked is sessionView that also reports degraded: some content read failed
// for a reason other than not-found or a permanently unavailable blob (a passed deadline,
// a transient I/O error), so the view was
// built with less than the store holds. The view is served as it is, but no cache may keep
// it (spec 030 D16).
func (vd ViewSettings) sessionViewChecked(c viewReader, who sessIdent, bs builtSession, hooks []store.HookRow, active bool, version string) (_ timeline.View, degraded bool, _ error) {
	v, degraded, _, err := vd.sessionViewPartial(c, who, bs, hooks, active, version)
	return v, degraded, err
}

// sessionViewPartial is sessionViewChecked that also reports partial: a stored content a
// row refers to was not found or is unavailable, so the view shows a placeholder where it
// may later show the content (another session can heal a shared blob, 045 D14, without
// changing this session's version). A partial view is correct for now, so memory may
// keep it, but no disk cache may: a restart rebuilds it from the store (045 round 2).
func (vd ViewSettings) sessionViewPartial(c viewReader, who sessIdent, bs builtSession, hooks []store.HookRow, active bool, version string) (_ timeline.View, degraded, partial bool, _ error) {
	ident := store.SessionIdent{Principal: who.principal, Client: who.client, Key: who.name}
	rows, err := c.SessionEffects(ident)
	if err != nil {
		return timeline.View{}, false, false, err
	}
	source, _, err := c.SessionSource(ident)
	if err != nil {
		return timeline.View{}, false, false, err
	}
	var failed, absent atomic.Bool
	content := func(hash string) []byte {
		b, err := c.Content(hash)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrContentUnavailable) {
				failed.Store(true)
			} else if hash != "" {
				absent.Store(true)
			}
			return nil
		}
		return b
	}
	rules := vd.Rules[who.client]
	attrRules, _ := rules.(core.AttributionRules)
	attrs := effects.Attribute(hooks, rows, attrRules, content, vd.Skew)
	labels := make([]timeline.EffectLabel, len(attrs))
	for i, a := range attrs {
		labels[i] = toLabel(a)
	}

	in := timeline.ViewInput{
		Session:   store.SessionRow{PrincipalID: who.principal, Client: who.client, SessionKey: who.name},
		Source:    source,
		Entries:   bs.entries,
		Facts:     bs.calls,
		Exchanges: bs.byID,
		Hooks:     hooks,
		Effects:   rows,
		Labels:    labels,
		Content:   content,
		Secrets:   vd.buildOptions().secrets,
		Orgs:      vd.orgLabels(bs),
		Lines:     lineCounter(content),
		Active:    active,
		Version:   version,
		TextLimit: entryCut,

		OldGrouping: vd.oldGrouping,
	}
	if rules != nil {
		in.Rules = rules
	}
	in.Summarizer, _ = rules.(core.ToolSummarizer)
	in.Prompts, _ = rules.(core.PromptReader)
	in.Background, _ = rules.(core.BackgroundPromptReader)
	in.Home, _ = os.UserHomeDir()

	if from, to := activityRange(bs, hooks); from > 0 {
		un, err := c.UnassignedConnsBetween(from, to, maxUnassignedNoted)
		if err != nil {
			return timeline.View{}, false, false, err
		}
		lookup := vd.harnessLookup()
		for _, e := range un {
			in.Unassigned = append(in.Unassigned, timeline.UnassignedConn{Host: e.Host, Port: e.Port, At: e.At,
				Label: toLabel(effects.Unassigned(e, lookup))})
		}
	}
	v := timeline.BuildView(in)
	return v, failed.Load(), absent.Load(), nil
}

// harnessLookup asks every client's attribution rules, by name, whether a host is its
// harness's own traffic.
func (vd ViewSettings) harnessLookup() effects.HarnessLookup {
	return Deps{Rules: vd.Rules}.harnessLookup("")
}

func toLabel(a effects.Attribution) timeline.EffectLabel {
	l := timeline.EffectLabel{Label: string(a.Label), Client: a.Client}
	if a.Tool != nil {
		l.Tool = &timeline.LabelTool{ID: a.Tool.ID, Name: a.Tool.Name, AgentID: a.Tool.AgentID}
	}
	for _, c := range a.Candidates {
		l.Candidates = append(l.Candidates, timeline.LabelTool{ID: c.ID, Name: c.Name, AgentID: c.AgentID})
	}
	return l
}

// lineCounter counts a file change's lines from its stored versions, by the diff the
// dialog shows: a created file's lines are all added, a deleted file's all removed. A
// change with no stored copy (binary or over the copy limit) has no count.
func lineCounter(content func(string) []byte) func(store.EffectRow) (int, int, bool) {
	return func(e store.EffectRow) (int, int, bool) {
		if e.Kind != string(core.EffectFileChange) {
			return 0, 0, false
		}
		switch {
		case e.Change == string(core.FileDeleted) && e.BeforeHash != "":
			_, r := effects.LineCounts(string(content(e.BeforeHash)), "")
			return 0, r, true
		case e.AfterHash == "":
			return 0, 0, false
		case e.BeforeHash == "":
			if e.Change != string(core.FileCreated) {
				return 0, 0, false
			}
			a, _ := effects.LineCounts("", string(content(e.AfterHash)))
			return a, 0, true
		}
		a, r := effects.LineCounts(string(content(e.BeforeHash)), string(content(e.AfterHash)))
		return a, r, true
	}
}

// activityRange is the session's first and last activity: its exchanges and hook events.
func activityRange(bs builtSession, hooks []store.HookRow) (from, to int64) {
	see := func(a, z int64) {
		if a > 0 && (from == 0 || a < from) {
			from = a
		}
		to = max(to, z)
	}
	for _, x := range bs.byID {
		see(x.StartedAt, max(x.StartedAt, x.EndedAt))
	}
	for _, h := range hooks {
		see(h.ReceivedAt, h.ReceivedAt)
	}
	return from, to
}

// lastActivity is when the session last did anything: its latest exchange start or hook.
func lastActivity(bs builtSession, hooks []store.HookRow) int64 {
	var last int64
	for _, x := range bs.byID {
		last = max(last, x.StartedAt)
	}
	for _, h := range hooks {
		last = max(last, h.ReceivedAt)
	}
	return last
}
