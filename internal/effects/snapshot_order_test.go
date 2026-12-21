package effects

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

type harnessFunc func([]byte) core.HarnessEvent

func (f harnessFunc) MapHarness(b []byte) core.HarnessEvent { return f(b) }

// orderStore is the store the runner saves through; before each checkpoint is saved it
// records how many hook rows a reader then sees for the session.
type orderStore struct {
	*store.Store
	dir      string
	mu       sync.Mutex
	saves    int
	hookRows []int // the session's hook rows a reader saw just before each save
}

func (c *orderStore) SaveCheckpoint(ctx context.Context, id store.SessionIdent, cp store.Checkpoint) error {
	r, err := store.OpenReader(c.dir)
	if err != nil {
		return err
	}
	rows, err := r.WithContext(ctx).HookEvents(id.Principal, id.Client, id.Key)
	_ = r.Close()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.saves++
	c.hookRows = append(c.hookRows, len(rows))
	c.mu.Unlock()
	return c.Store.SaveCheckpoint(ctx, id, cp)
}

// Spec 061 D28 (review item 5): a brand-new session cannot have snapshot rows before its
// first hook event: a checkpoint starts only from the hook sink's OnStored, which runs after
// the hook row has committed. So the cleanup, which deletes a session's snapshots only once
// it holds no other row, never meets a new session's snapshots alone; and a session whose
// snapshots it keeps for a used-again session is covered in the store's tests
// (TestPrune_SessionUsedAgainAfterMark).
func TestSnapshotsFollowTheFirstHookRow(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := &orderStore{Store: st, dir: dir}
	work := resolve(t.TempDir())
	write(t, work+"/a.txt", "one")

	r := newTestRunner(t, st)
	r.store, r.files = cs, true
	mapper := harnessFunc(func([]byte) core.HarnessEvent {
		return core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: "fresh", WorkDir: work, ToolName: "Bash"}
	})
	sink := hooks.NewSink(hooks.Config{QueueSize: 4, Workers: 1, MemoryLimit: 1 << 20,
		Mappers: func(string) core.HarnessMapper { return mapper }, OnStored: r.OnStored}, st, zap.NewNop())
	sink.Submit("client-a", 1, time.Now(), []byte(`{"first":true}`))
	if n := sink.Close(t.Context()); n != 0 {
		t.Fatalf("%d hook events not stored", n)
	}
	for deadline := time.Now().Add(10 * time.Second); r.Counts().Checkpoints == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no checkpoint ran")
		}
	}
	r.Close(context.Background())

	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.saves == 0 {
		t.Fatal("no checkpoint was saved")
	}
	for i, n := range cs.hookRows {
		if n == 0 {
			t.Errorf("checkpoint %d was saved before the session had a hook row", i)
		}
	}
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "fresh"}
	before, err := st.LoadSnapshot(t.Context(), id)
	if err != nil || len(before) == 0 {
		t.Fatalf("snapshot = %v, %v; want rows", before, err)
	}
	// A cleanup of everything older than a day leaves the new session whole, snapshot too.
	cutoff, err := store.PruneCutoff(time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Prune(t.Context(), cutoff, store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	after, err := st.LoadSnapshot(t.Context(), id)
	if err != nil || len(after) != len(before) {
		t.Errorf("snapshot after the cleanup = %d rows, %v; want %d", len(after), err, len(before))
	}
}
