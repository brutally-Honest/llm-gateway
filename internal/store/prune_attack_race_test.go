package store_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Attack (data loss): between every two cleanup transactions (marks, session batches and,
// above all, the content phase, where a deleted session's messages, blocks and tool values
// are being removed one level at a time), a new recent call is stored that resends an old,
// marked session's whole history: the same message hashes, block hashes and tool values,
// plus a fresh turn. Every such call must keep every hash it names.
func TestPruneAttack_ResendDeletedHistoryBetweenEveryTransaction(t *testing.T) {
	defer store.SetPrunePauseForTest(0, 0)() // nothing waits for the lock, so a pause only costs time
	for seed := range uint64(4) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 9061))
			defer store.SetPruneBatchesForTest(1+rng.IntN(3), 1+rng.IntN(3), 1+rng.IntN(4))()
			dir := t.TempDir()
			s, _ := open(t, dir)
			w := &refsWorld{t: t, s: s, needed: map[string][]string{}}
			sys := json.RawMessage(`[{"type":"text","text":"sys ` + strings.Repeat("y", store.InlineMax) + `"}]`)
			tools := json.RawMessage(`[{"name":"Bash"}]`)
			sharedTool := []string{`{"type":"text","text":"ls"}`}
			var olds []*convo
			for i := range 4 {
				c := &convo{rng: rng, id: fmt.Sprintf("old%d", i), sharedTool: sharedTool}
				for k := range 3 {
					c.turn()
					w.save(c.id, daysAgo(40+float64(k)/1000), c.call(sys, tools))
				}
				olds = append(olds, c)
			}
			n := 0
			s.SetPruneStepForTest(func(step string) error {
				if !strings.HasSuffix(step, "-commit") {
					return nil
				}
				n++
				f := olds[rng.IntN(len(olds))].fork(fmt.Sprintf("new%d", n))
				f.turn()
				w.save(f.id, pruneNow.Add(-1e9), f.call(sys, tools))
				return nil
			})
			prune(t, s, 30)
			s.SetPruneStepForTest(nil)
			prune(t, s, 30) // the second run removes what only the first run's old calls named
			db := rawDB(t, dir)
			w.check(dir, db)
			t.Logf("%d calls stored during the run", n)
		})
	}
}
