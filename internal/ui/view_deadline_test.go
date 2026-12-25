package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// slowPrompts reads prompt hooks; when armed, a read ends only once the request's time is up.
type slowPrompts struct {
	testRules
	expire *func()
}

func (r slowPrompts) PromptOf(payload []byte) (string, bool) {
	if *r.expire != nil {
		(*r.expire)()
	}
	var p struct {
		Prompt string `json:"prompt"`
	}
	return p.Prompt, json.Unmarshal(payload, &p) == nil && p.Prompt != ""
}

// A view whose texts could not all be read in the request's time is not an answer: the prompts
// not read would be rows with no text. The page asks once more on a 504, and finds the view the
// background finished.
func TestView_TimeUpHalfwayIsATimeout(t *testing.T) {
	e := newDiskEnv(t)
	e.call("a", 1, 0, 0, "user:fix the retry")
	for i, text := range []string{"fix the retry", "add a test", "run it"} {
		payload, _ := json.Marshal(map[string]string{"prompt": text})
		rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: int64(i + 1),
			ReceivedAt: baseTime.Add(time.Duration(10*i) * time.Second), Payload: payload,
			Event: core.HarnessEvent{Phase: core.PhasePrompt, SessionKey: "k", SourceName: "prompt"}}
		if err := e.s.SaveHook(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	var expire func()
	e.dep.Rules["cc"] = slowPrompts{expire: &expire}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	// cancel returns once every context made from ctx has ended too
	expire = func() { <-ctx.Done(); cancel() }
	path := "http://" + addr + "/api/sessions/" + sid() + "/view"
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("the half-read view = %d %s, want 504", rec.Code, rec.Body)
	}
	if !e.dep.Views.Wait(t.Context()) {
		t.Fatal("the background build did not end")
	}
	e.flush()
	if n := len(e.files("v")); n != 1 {
		t.Errorf("%d views on disk after the background build, want 1", n)
	}
	var v timeline.View
	if err := json.Unmarshal(e.mustGet("/api/sessions/"+sid()+"/view"), &v); err != nil {
		t.Fatal(err)
	}
	for _, turn := range v.Turns {
		if turn.Title == "" {
			t.Errorf("turn %d has no text", turn.N)
		}
	}
	if v.Overview.Prompts != 3 {
		t.Errorf("prompts = %d, want 3", v.Overview.Prompts)
	}
}
