package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The helper process: with LLMGW_PRUNE_HELPER set to a store folder, this "test" opens the
// store as a second process (as `gateway prune` does beside a running gateway), runs one
// cleanup at 30 days before pruneNow and prints its result as JSON. LLMGW_PRUNE_BATCHES
// sets small batches so the run has many transactions.
func TestPruneHelperProcess(t *testing.T) {
	dir := os.Getenv("LLMGW_PRUNE_HELPER")
	if dir == "" {
		t.Skip("helper process only")
	}
	if os.Getenv("LLMGW_PRUNE_BATCHES") != "" {
		defer store.SetPruneBatchesForTest(3, 5, 4)()
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		fmt.Println(`{"error":` + strconv.Quote(err.Error()) + `}`)
		os.Exit(2)
	}
	if os.Getenv("LLMGW_PRUNE_READY") != "" {
		fmt.Println("ready")
	}
	res, err := s.Prune(context.Background(), cutoff(t, 30), store.PruneOptions{})
	if err != nil {
		fmt.Println(`{"error":` + strconv.Quote(err.Error()) + `}`)
		os.Exit(3)
	}
	b, _ := json.Marshal(res)
	fmt.Println(string(b))
	_ = s.Close()
	os.Exit(0)
}

func helperCmd(t *testing.T, dir string, env ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPruneHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), append([]string{"LLMGW_PRUNE_HELPER=" + dir}, env...)...)
	return cmd
}

// AC19 across processes: capture in this process at full speed while another process
// cleans; nothing is lost and every captured body reads back. SQLite's busy timeout is the
// only thing between the two writers, so the longest write here is the pause capture saw.
func TestPrune_CaptureDuringCleanupOtherProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a process")
	}
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	var shared [][]byte
	for i := range 60 {
		b := big(uint64(1000 + i))
		shared = append(shared, b)
		f.call(fmt.Sprintf("old%d", i), daysAgo(40), b, big(uint64(2000+i)))
		f.hook(fmt.Sprintf("old%d", i), daysAgo(40), fmt.Sprintf("h%d", i))
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var saved []string
	var maxPause atomic.Int64
	var failed atomic.Value
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				id := fmt.Sprintf("live-%d-%d", w, i)
				start := time.Now()
				if err := f.save(id, fmt.Sprintf("live%d", w), pruneNow, shared[(w*11+i)%len(shared)],
					big(uint64(9000+w*100000+i))); err != nil {
					failed.Store(err)
					return
				}
				if d := int64(time.Since(start)); d > maxPause.Load() {
					maxPause.Store(d)
				}
				mu.Lock()
				saved = append(saved, id)
				mu.Unlock()
			}
		}()
	}
	out, err := helperCmd(t, dir, "LLMGW_PRUNE_BATCHES=1").Output()
	stop()
	wg.Wait()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	var res store.PruneResult
	if err := json.Unmarshal(lastLine(out), &res); err != nil {
		t.Fatalf("helper output %q: %v", out, err)
	}
	if e, _ := failed.Load().(error); e != nil {
		t.Fatalf("a capture write failed during the other process's cleanup: %v", e)
	}
	if res.Sessions != 60 {
		t.Errorf("helper deleted %d sessions, want 60", res.Sessions)
	}
	t.Logf("%d writes during the cleanup; longest write %v; helper's longest lock %v over %d batches in %v",
		len(saved), time.Duration(maxPause.Load()), res.LongestLock, res.Batches, res.Duration)
	r := openReader(t, dir)
	for _, id := range saved {
		ex, err := r.Exchange(id)
		if err != nil {
			t.Fatalf("captured call %s lost: %v", id, err)
		}
		if _, err := r.Content(ex.RequestBody); err != nil {
			t.Fatalf("captured call %s lost its body: %v", id, err)
		}
	}
	assertConsistent(t, dir, rawDB(t, dir))
}

func lastLine(b []byte) []byte {
	lines := splitLines(b)
	for i := len(lines) - 1; i >= 0; i-- {
		if len(lines[i]) > 0 && lines[i][0] == '{' {
			return lines[i]
		}
	}
	return nil
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range b {
		if c == '\n' {
			out = append(out, b[start:i])
			start = i + 1
		}
	}
	return append(out, b[start:])
}

// AC22 with a real crash: the cleanup process is killed (SIGKILL) at several points of
// its run; each time the store opens consistent, and a final run finishes the job.
func TestPrune_KilledProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns processes")
	}
	dir := t.TempDir()
	{
		s, _ := open(t, dir)
		f := newFx(t, s)
		for i := range 80 {
			f.call(fmt.Sprintf("old%d", i), daysAgo(40), big(uint64(i)), big(uint64(5000+i)))
			f.fileChange(fmt.Sprintf("old%d", i), daysAgo(40), big(uint64(7000+i)))
		}
		f.call("kept", daysAgo(1), big(0), nil)
		_ = s.Close()
	}
	for _, after := range []time.Duration{40 * time.Millisecond, 120 * time.Millisecond, 300 * time.Millisecond} {
		cmd := helperCmd(t, dir, "LLMGW_PRUNE_BATCHES=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(after)
		_ = cmd.Process.Signal(syscall.SIGKILL)
		_ = cmd.Wait()

		s, err := store.Open(dir, zap.NewNop())
		if err != nil {
			t.Fatalf("open after a kill at %v: %v", after, err)
		}
		db := rawDB(t, dir)
		assertConsistent(t, dir, db)
		for i := range 80 {
			key := fmt.Sprintf("old%d", i)
			ex := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = ?`, key)
			ef := count(t, db, `SELECT COUNT(*) FROM effects WHERE session_key = ?`, key)
			if ex != ef {
				t.Errorf("after a kill at %v: session %s half deleted (%d calls, %d effects)", after, key, ex, ef)
			}
		}
		_ = s.Close()
	}
	s, _ := open(t, dir)
	if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dir)
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges`); n != 1 {
		t.Errorf("%d calls left, want the kept one", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content`); n != 2 {
		t.Errorf("%d content rows left, want the kept call's request and response", n)
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}
