package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// preClassifierRules is the Claude Code profile with the side-call rule it had before spec
// 056: a side call is told from the user texts alone, and named by them. Every other rule
// is the profile's own.
type preClassifierRules struct{ claudecode.Profile }

func (p preClassifierRules) SideCallOf(s timeline.CallShape) (string, bool) {
	if !p.IsSideCall(s.UserTexts) {
		return "", false
	}
	return p.SideCallName(s.UserTexts), true
}

// uiBodies is what the UI answers for every session of a store with rules: the sessions
// list and each session's view, as bytes.
func uiBodies(t *testing.T, r *store.Reader, rules ui.ClientRules) [][]byte {
	t.Helper()
	d := ui.Deps{Addr: "127.0.0.1:7199", Reader: r, Rules: map[string]ui.ClientRules{claudecode.Name: rules}, Ctx: t.Context(),
		Digests: ui.NewDigestCache(t.Context(), nil), Timelines: ui.NewTimelineCache(t.Context(), nil), Views: ui.NewViewCache()}
	t.Cleanup(func() {
		bg := context.Background()
		if !d.Views.Wait(bg) || !d.Digests.Wait(bg) || !d.Timelines.Wait(bg) {
			t.Error("background work did not finish")
		}
	})
	h := ui.Handler(d)
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	getSessionsReady(t, h, &page)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7199/api/sessions", nil))
	out := [][]byte{rec.Body.Bytes()}
	for _, it := range page.Items {
		var v json.RawMessage
		getJSON(t, h, "/api/sessions/"+it.ID+"/view", &v)
		out = append(out, v)
	}
	if len(page.Items) == 0 {
		t.Fatal("no sessions")
	}
	return out
}

// 056 AC24: sessions with no classifier call (the committed session fixture and the 018
// side-call session) give byte-identical sessions lists and views with the 056 rule and with
// the rule before it. The control, an auto-mode session, must differ, or the comparison
// proves nothing.
func TestUI_SessionsWithoutClassifierGroupAsBefore(t *testing.T) {
	for _, c := range []struct {
		name string
		open func(t *testing.T) string
		same bool
	}{
		{"committed fixture", fixtureStore, true},
		{"018 side calls", captureSideCallStore, true},
		{"control: auto mode", func(t *testing.T) string { return captureAutoModeStore(t, "one_classifier") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, err := store.OpenReader(c.open(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			now, before := uiBodies(t, r, claudecode.Profile{}), uiBodies(t, r, preClassifierRules{})
			same := len(now) == len(before)
			for i := 0; same && i < len(now); i++ {
				same = bytes.Equal(now[i], before[i])
			}
			if same != c.same {
				t.Errorf("same = %v, want %v:\nnow    %s\nbefore %s", same, c.same, bytes.Join(now, []byte("\n")), bytes.Join(before, []byte("\n")))
			}
		})
	}
}

// preNewerTitleRules is the Claude Code profile with the side-call rule it had before spec
// 056 item 9: the classifier and 018's title format are side calls, the newer title format
// is not. Every other rule is the profile's own.
type preNewerTitleRules struct{ claudecode.Profile }

func (p preNewerTitleRules) SideCallOf(s timeline.CallShape) (string, bool) {
	name, side := p.Profile.SideCallOf(s)
	if side && strings.HasSuffix(name, "title generation") && !p.IsSideCall(s.UserTexts) {
		return "", false
	}
	return name, side
}

// 056 AC31: sessions without the newer title format (the committed session fixture, the 018
// side-call session, and both auto-mode sessions with 018's title format) give byte-identical
// sessions lists and views with item 9's rule and the rule before it. The control, the
// session with the newer title call, must differ.
func TestUI_SessionsWithoutNewerTitleGroupAsBefore(t *testing.T) {
	autoMode := func(session string) func(t *testing.T) string {
		return func(t *testing.T) string { return captureAutoModeStore(t, session) }
	}
	for _, c := range []struct {
		name string
		open func(t *testing.T) string
		same bool
	}{
		{"committed fixture", fixtureStore, true},
		{"018 side calls", captureSideCallStore, true},
		{"one classifier, 018 title", autoMode("one_classifier"), true},
		{"two classifiers, 018 title", autoMode("two_classifiers"), true},
		{"control: newer title", autoMode("two_classifiers_new_title"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, err := store.OpenReader(c.open(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			now, before := uiBodies(t, r, claudecode.Profile{}), uiBodies(t, r, preNewerTitleRules{})
			same := len(now) == len(before)
			for i := 0; same && i < len(now); i++ {
				same = bytes.Equal(now[i], before[i])
			}
			if same != c.same {
				t.Errorf("same = %v, want %v:\nnow    %s\nbefore %s", same, c.same, bytes.Join(now, []byte("\n")), bytes.Join(before, []byte("\n")))
			}
		})
	}
}
