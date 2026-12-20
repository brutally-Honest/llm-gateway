package effects

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Review 2, item 2: with file tracking on, normal use queues content for the cleanup (a
// snapshot row whose file changed names a new copy, so the old copy is queued). That is not
// an interrupted cleanup: with nothing old, the plan has nothing to do and says so, and the
// next real cleanup still checks what is queued.
func TestFileTrackingLeftoversAreNotAnInterruptedCleanup(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := resolve(t.TempDir())

	r := newTestRunner(t, st)
	r.files = true
	mapper := harnessFunc(func([]byte) core.HarnessEvent {
		return core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: "tracked", WorkDir: work, ToolName: "Bash"}
	})
	sink := hooks.NewSink(hooks.Config{QueueSize: 4, Workers: 1, MemoryLimit: 1 << 20,
		Mappers: func(string) core.HarnessMapper { return mapper }, OnStored: r.OnStored}, st, zap.NewNop())
	// The file changes between tool calls, as a coding agent's edits do.
	for i, text := range []string{"one", "two", "three"} {
		write(t, work+"/a.txt", text)
		want := r.Counts().Checkpoints + 1
		sink.Submit("client-a", int64(i+1), time.Now(), []byte(`{"n":1}`))
		for deadline := time.Now().Add(10 * time.Second); r.Counts().Checkpoints < want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("checkpoint %d did not run", want)
			}
		}
	}
	if n := sink.Close(t.Context()); n != 0 {
		t.Fatalf("%d hook events not stored", n)
	}
	r.Close(context.Background())

	cutoff, err := store.PruneCutoff(time.Now(), 30)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := st.PlanPrune(t.Context(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Pending == 0 {
		t.Fatal("file tracking queued nothing: this test no longer covers normal leftovers")
	}
	if plan.Interrupted {
		t.Errorf("normal leftovers (%d queued) are described as an interrupted cleanup", plan.Pending)
	}
	if plan.Sessions+plan.Exchanges+plan.HookEvents+plan.Effects != 0 {
		t.Errorf("plan = %+v, want nothing old", plan)
	}
	// A cleanup checks them all the same: what nothing names goes, the rest (here the
	// effect rows still name the old copies) leaves the queue.
	if _, err := st.Prune(t.Context(), cutoff, store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	if plan, err = st.PlanPrune(t.Context(), cutoff); err != nil || plan.Pending != 0 {
		t.Errorf("after the cleanup %d queued, %v; want none", plan.Pending, err)
	}
}
