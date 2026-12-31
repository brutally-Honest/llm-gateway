package sessionfixtures

import (
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Fixture is one named session: Fill stores it and returns its id.
type Fixture struct {
	Name string
	Fill func(testing.TB, *store.Store) string
}

// All is every session of this package, in a fixed order. Each fits in one store with the
// others, except that the three auto-mode sessions share a key (AutoMode).
func All() []Fixture {
	auto := func(folder string) func(testing.TB, *store.Store) string {
		return func(t testing.TB, s *store.Store) string {
			t.Helper()
			return AutoMode(t, s, folder)
		}
	}
	return []Fixture{
		{"committed", Committed},
		{"task_notifications", TaskNotifications},
		{"side_calls", SideCalls},
		{"auto_one_classifier", auto("one_classifier")},
		{"auto_two_classifiers", auto("two_classifiers")},
		{"auto_two_classifiers_new_title", auto("two_classifiers_new_title")},
		{"parallel_subagents", ParallelSubagents},
		{"nested_subagent", NestedSubagent},
		{"resumed_subagent", ResumedSubagent},
		{"subagent_message", SubagentMessage},
		{"report_in_id_reminder", ReportInIDReminder},
		{"finish_notices", FinishNotices},
		{"bang_commands", BangCommands},
		{"started_with_agent", StartedWithAgent},
		{"old_capture", OldCapture},
		{"four_rows", FourRows},
		{"shared_thread", SharedThread},
		{"unanswered_prompts", UnansweredPrompts},
		{"repeated_messages", RepeatedMessages},
		{"long_output", LongOutput},
		{"caught_halfway", CaughtHalfway},
		{"ids_midway", IDsMidway},
		{"unanswered_commands", UnansweredCommands},
	}
}
