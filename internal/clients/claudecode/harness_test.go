package claudecode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

func TestMapHarness_EachInScopeEvent(t *testing.T) {
	want := map[string]core.HarnessPhase{
		"PreToolUse": core.PhasePreTool, "PostToolUse": core.PhasePostTool,
		"PostToolUseFailure": core.PhasePostToolFailed, "PostToolBatch": core.PhaseToolBatchDone,
		"UserPromptSubmit": core.PhasePrompt, "SessionStart": core.PhaseSessionStart,
		"SessionEnd": core.PhaseSessionEnd, "Stop": core.PhaseTurnEnd, "StopFailure": core.PhaseTurnFailed,
		"SubagentStart": core.PhaseAgentStart, "SubagentStop": core.PhaseAgentEnd,
		"PermissionRequest": core.PhasePermissionRequested, "PermissionDenied": core.PhasePermissionDenied,
		"Notification": core.PhaseNotice, "PreCompact": core.PhaseCompactStart, "PostCompact": core.PhaseCompactEnd,
	}
	if len(want) != 16 {
		t.Fatalf("table has %d events", len(want))
	}
	for name, phase := range want {
		body := fmt.Sprintf(`{"hook_event_name":%q,"session_id":"s1","tool_use_id":"tu1","tool_name":"Bash","tool_input":{ "command": "ls" },"agent_id":"a1","agent_type":"Explore"}`, name)
		ev := Profile{}.MapHarness([]byte(body))
		if ev.Phase != phase || ev.SourceName != name || ev.SessionKey != "s1" || ev.ToolCallID != "tu1" ||
			ev.ToolName != "Bash" || ev.AgentID != "a1" || ev.AgentType != "Explore" ||
			string(ev.ToolInput) != `{"command":"ls"}` {
			t.Errorf("%s: got %+v", name, ev)
		}
	}
}

// 070 AC18: the tool's own run time is read from the hooks that carry it; a missing, negative
// or absurd figure is unknown, never 0.
func TestMapHarness_Duration(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       time.Duration
		known      bool
	}{
		{"post", `{"hook_event_name":"PostToolUse","duration_ms":1234}`, 1234 * time.Millisecond, true},
		{"failure", `{"hook_event_name":"PostToolUseFailure","duration_ms":0}`, 0, true},
		{"fraction", `{"hook_event_name":"PostToolUse","duration_ms":12.5}`, 12500 * time.Microsecond, true},
		{"missing", `{"hook_event_name":"PreToolUse"}`, 0, false},
		{"null", `{"hook_event_name":"PostToolUse","duration_ms":null}`, 0, false},
		{"text", `{"hook_event_name":"PostToolUse","duration_ms":"9"}`, 0, false},
		{"negative", `{"hook_event_name":"PostToolUse","duration_ms":-1}`, 0, false},
		{"absurd", `{"hook_event_name":"PostToolUse","duration_ms":1e30}`, 0, false},
	} {
		got := Profile{}.MapHarness([]byte(c.body)).Duration
		if (got != nil) != c.known || (got != nil && *got != c.want) {
			t.Errorf("%s: duration = %v, want %v (known %v)", c.name, got, c.want, c.known)
		}
	}
}

func TestMapHarness_UnknownEventKeepsName(t *testing.T) {
	ev := Profile{}.MapHarness([]byte(`{"hook_event_name":"FutureThing","session_id":"s"}`))
	if ev.Phase != core.PhaseUnknown || ev.SourceName != "FutureThing" || ev.SessionKey != "s" {
		t.Errorf("got %+v", ev)
	}
}

func TestMapHarness_NotJSONIsUnknown(t *testing.T) {
	for _, b := range []string{"not json", "[1,2]", "null", `{"hook_event_name":`} {
		ev := Profile{}.MapHarness([]byte(b))
		if ev.Phase != core.PhaseUnknown || ev.SourceName != "" {
			t.Errorf("%q: got %+v", b, ev)
		}
	}
}

func TestMapHarness_EmptyAndNoEventName(t *testing.T) {
	for _, b := range []string{"", `{}`, `{"session_id":"s9"}`, `{"hook_event_name":5}`} {
		ev := Profile{}.MapHarness([]byte(b))
		if ev.Phase != core.PhaseUnknown || ev.SourceName != "" {
			t.Errorf("%q: got %+v", b, ev)
		}
	}
	if ev := (Profile{}).MapHarness([]byte(`{"session_id":"s9"}`)); ev.SessionKey != "s9" {
		t.Errorf("readable session lost: %+v", ev)
	}
}

func TestMapHarness_ConcurrentSubagentsKeepOwnIDs(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("agent-%d", i)
			ev := Profile{}.MapHarness([]byte(fmt.Sprintf(`{"hook_event_name":"SubagentStart","session_id":"s","agent_id":%q,"agent_type":"t%d"}`, id, i)))
			if ev.AgentID != id || ev.AgentType != fmt.Sprintf("t%d", i) {
				t.Errorf("agent %d: got %+v", i, ev)
			}
		}()
	}
	wg.Wait()
}

func TestMapHarness_SessionIDVerbatim(t *testing.T) {
	for _, id := range []string{" Abc-DEF ", "UPPER", "aéb", ""} {
		ev := Profile{}.MapHarness([]byte(fmt.Sprintf(`{"hook_event_name":"Stop","session_id":%q}`, id)))
		if ev.SessionKey != id {
			t.Errorf("%q became %q", id, ev.SessionKey)
		}
	}
}

// 018 AC8: a task notification is a background prompt; a prompt that only quotes one is not.
func TestProfile_TaskNotificationIsBackgroundPrompt(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "task_notifications", "03-hook-notice-turn-open.json"))
	if err != nil {
		t.Fatal(err)
	}
	notice, ok := (Profile{}).PromptOf(b)
	if !ok || !(Profile{}).IsBackgroundPrompt(notice) {
		t.Fatalf("notice %q: not a background prompt", notice)
	}
	if !(Profile{}).IsBackgroundPrompt(strings.Replace(notice, "<task-notification>", `<task-notification id="9">`, 1)) {
		t.Error("a notice with an attribute is not a background prompt")
	}
	for _, p := range []string{"Commit this.", "<task-notification shows up as a turn>", "Why did <task-notification> show up as a turn?", ""} {
		if (Profile{}).IsBackgroundPrompt(p) {
			t.Errorf("%q: a background prompt", p)
		}
	}
}
