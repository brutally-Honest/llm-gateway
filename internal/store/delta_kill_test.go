package store_test

import (
	"bufio"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// killChat is conversation k of the kill test, the same bytes in both processes.
func killChat(k int) *chat { return newChat(fmt.Sprintf("k%d", k), uint64(500+k), 2500).grown(4) }

// The helper process: with LLMGW_KILL_HELPER set to a store folder it records calls, converts and
// cleans up at once, and prints the id of every call once it is stored, until it is killed.
func TestKillHelperProcess(t *testing.T) {
	dir := os.Getenv("LLMGW_KILL_HELPER")
	if dir == "" {
		t.Skip("helper process only")
	}
	// The age a leftover must have stays the real one: the sweep must not take the file of a write
	// that is going on.
	store.SetConvertPaceForTest(0, 0, time.Millisecond)
	store.SetPrunePauseForTest(0, 0)
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		fmt.Println("error", err)
		os.Exit(2)
	}
	round := os.Getenv("LLMGW_KILL_ROUND")
	for k := range 2 {
		go func() {
			c := killChat(k)
			for i := 0; ; i++ {
				b := c.next()
				id := fmt.Sprintf("%s-%d-%d", round, k, i)
				if err := trySend(t, s, id, fmt.Sprintf("r%s-%d", round, k), pruneNow.Add(time.Duration(i)*time.Second), b); err != nil {
					fmt.Println("error", err)
					return
				}
				fmt.Println("stored", id, sum(b))
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	go func() {
		for {
			if _, err := s.ConvertBodies(context.Background()); err != nil {
				fmt.Println("error", err)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for {
		if _, err := s.Prune(context.Background(), cutoff(t, 30), store.PruneOptions{}); err != nil {
			fmt.Println("error", err)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// Rule 4 (R4): a process killed at any moment of a write, a conversion and a cleanup loses
// nothing it had stored; the next one goes on, and the leftovers go.
func TestRule4_KilledAtAnyMoment(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("spawns processes")
	}
	fast(t)
	o := seedOld(t, 3, 14, 2500)
	s, _ := open(t, o.dir)
	for i := range 30 { // something for each cleanup to do
		send(t, s, fmt.Sprintf("old%d", i), fmt.Sprintf("old%d", i/3), daysAgo(60), newChat("old", uint64(i), 2500).next())
	}
	_ = s.Close()
	stored := map[string]string{}
	rng := rand.New(rand.NewPCG(78, 4))
	const rounds = 6
	for round := range rounds {
		cmd := exec.Command(os.Args[0], "-test.run=^TestKillHelperProcess$", "-test.count=1")
		cmd.Env = append(os.Environ(), "LLMGW_KILL_HELPER="+o.dir, fmt.Sprintf("LLMGW_KILL_ROUND=%d", round))
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		left := 1 + rng.IntN(25) // kill it after that many stored calls, and a little later
		late := time.Duration(rng.IntN(6000)) * time.Microsecond
		for sc := bufio.NewScanner(out); sc.Scan(); {
			f := strings.Fields(sc.Text())
			if len(f) == 3 && f[0] == "stored" {
				stored[f[1]] = f[2]
				if left--; left == 0 {
					time.Sleep(late)
					_ = cmd.Process.Kill()
				}
			} else if len(f) > 0 && f[0] == "error" {
				t.Errorf("round %d: %s", round, sc.Text())
			}
		}
		_ = cmd.Wait()

		r, err := store.OpenReader(o.dir)
		if err != nil {
			t.Fatal(err)
		}
		for id, hash := range stored {
			ex, err := r.Exchange(id)
			if err != nil || ex.RequestBody != hash {
				t.Fatalf("round %d: call %s was stored and is gone: %v", round, id, err)
			}
			if _, err := r.Content(hash); err != nil {
				t.Fatalf("round %d: the body of %s: %v", round, id, err)
			}
		}
		for i, b := range o.bodies {
			if _, err := r.Content(sum(b)); err != nil {
				t.Fatalf("round %d: old body %d: %v", round, i, err)
			}
		}
		_ = r.Close()
	}
	s, _ = open(t, o.dir)
	db := rawDB(t, o.dir)
	convert(t, s)
	prune(t, s, 30)
	wantBodies(t, o.dir, o.bodies...)
	assertConsistent(t, o.dir, db)
	assertNoTrash(t, o.dir, db)
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key LIKE 'old%'`); n != 0 {
		t.Errorf("%d old calls left", n)
	}
	if len(stored) < rounds {
		t.Errorf("only %d calls were stored in %d rounds", len(stored), rounds)
	}
}
