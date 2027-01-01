package store_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// chat is a made-up conversation that grows as a client's does: each body holds every message
// so far, a marker on the last one that moves, and the same long end.
type chat struct {
	rng  *rand.Rand
	name string
	tail string
	msgs []string
	per  int // bytes of one message
}

func newChat(name string, seed uint64, per int) *chat {
	c := &chat{rng: rand.New(rand.NewPCG(seed, 78)), name: name, per: per}
	c.tail = c.text(3 * per / 2)
	return c
}

// grown is the chat with n calls behind it.
func (c *chat) grown(n int) *chat {
	for range n {
		c.grow()
	}
	return c
}

var words = func() []string {
	r := rand.New(rand.NewPCG(78, 78))
	out := make([]string, 4000)
	for i := range out {
		b := make([]byte, 2+r.IntN(9))
		for j := range b {
			b[j] = byte('a' + r.IntN(26))
		}
		out[i] = string(b)
	}
	return out
}()

func (c *chat) text(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(words[c.rng.IntN(len(words))])
		b.WriteByte(' ')
	}
	return b.String()[:n]
}

// next is the body of the next call, two messages longer than the one before.
func (c *chat) next() []byte {
	c.grow()
	return c.body()
}

func (c *chat) grow() { c.msgs = append(c.msgs, c.text(c.per), c.text(c.per/4)) }

func (c *chat) body() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"model":"m","who":%q,"messages":[`, c.name)
	for i, m := range c.msgs {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"content":%q`, m)
		if i == len(c.msgs)-1 {
			b.WriteString(`,"cache_control":{"type":"ephemeral"}`)
		}
		b.WriteByte('}')
	}
	fmt.Fprintf(&b, `],"system":%q}`, c.tail)
	return b.Bytes()
}

// send stores one call of session key with body as its request.
func send(t testing.TB, s *store.Store, id, key string, at time.Time, body []byte) {
	t.Helper()
	if err := trySend(t, s, id, key, at, body); err != nil {
		t.Fatal(err)
	}
}

func trySend(t testing.TB, s *store.Store, id, key string, at time.Time, b []byte) error {
	t.Helper()
	ex := exchange(id, b, []byte("reply "+id))
	ex.SessionKey, ex.Client, ex.Start, ex.End = key, "client-a", at, at.Add(time.Second)
	return s.SaveExchange(t.Context(), ex)
}

// wantBodies checks that every body reads back byte for byte.
func wantBodies(t *testing.T, dir string, bodies ...[]byte) {
	t.Helper()
	r := openReader(t, dir)
	for i, b := range bodies {
		if got, err := r.Content(sum(b)); err != nil || !bytes.Equal(got, b) {
			t.Errorf("body %d: %d bytes, %v; want the %d bytes sent", i, len(got), err, len(b))
		}
	}
}

func flip(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// deltaPair stores two calls of one session: a full copy and a delta on it.
func deltaPair(t *testing.T, s *store.Store, db *sql.DB) (full, delta []byte) {
	t.Helper()
	c := newChat("pair", 1, 8000)
	full, delta = c.next(), c.next()
	send(t, s, "p1", "pair", pruneNow, full)
	send(t, s, "p2", "pair", pruneNow.Add(time.Minute), delta)
	if baseOf(db, sum(full)) != "" || baseOf(db, sum(delta)) != sum(full) {
		t.Fatalf("bases = %q, %q; want a full copy and a delta on it", baseOf(db, sum(full)), baseOf(db, sum(delta)))
	}
	return full, delta
}

// Rule 1 (R1): what was stored reads the same, and what cannot be rebuilt right is "not
// stored", never a wrong body: a damaged or missing delta, a damaged or missing full copy, and a
// full copy that reads well but is another body.
func TestRule1_SameBytesOrNotStored(t *testing.T) {
	t.Parallel()
	for name, harm := range map[string]func(t *testing.T, dir, full, delta string){
		"delta damaged": func(t *testing.T, dir, full, delta string) { flip(t, store.DeltaPathForTest(dir, delta, full)) },
		"delta missing": func(t *testing.T, dir, full, delta string) { _ = os.Remove(store.DeltaPathForTest(dir, delta, full)) },
		"delta empty": func(t *testing.T, dir, full, delta string) {
			_ = os.WriteFile(store.DeltaPathForTest(dir, delta, full), nil, 0o600)
		},
		"full copy damaged": func(t *testing.T, dir, full, _ string) { flip(t, blobPath(dir, full)) },
		"full copy missing": func(t *testing.T, dir, full, _ string) { _ = os.Remove(blobPath(dir, full)) },
		"full copy is another body of its size": func(t *testing.T, dir, full, _ string) {
			b, err := openReader(t, dir).Content(full)
			if err != nil {
				t.Fatal(err)
			}
			b = bytes.Clone(b)
			b[len(b)/2] ^= 1
			if err := os.WriteFile(blobPath(dir, full), zstdBytes(t, b), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := open(t, dir)
			full, delta := deltaPair(t, s, rawDB(t, dir))
			wantBodies(t, dir, full, delta)
			harm(t, dir, sum(full), sum(delta))
			if got, err := openReader(t, dir).Content(sum(delta)); !errors.Is(err, store.ErrContentUnavailable) || got != nil {
				t.Errorf("Content = %d bytes, %v; want ErrContentUnavailable and no bytes", len(got), err)
			}
		})
	}
}

// D17: a delta that does not give the body back is not used when the call is recorded: the body
// is stored whole, while it is still in memory.
func TestRule1_RecordedDeltaIsProved(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 21, 8000)
	full, next := c.next(), c.next()
	send(t, s, "r1", "k", pruneNow, full)
	s.SetSpoilDeltaForTest(func(d []byte) []byte { d[len(d)/2] ^= 0xff; return d })
	send(t, s, "r2", "k", pruneNow.Add(time.Minute), next)
	if baseOf(db, sum(next)) != "" {
		t.Error("a delta that is wrong was used")
	}
	wantBodies(t, dir, full, next)
}

// Rule 3 (R3): a full copy stays while a delta needs it, also when its own call is long gone,
// and goes with the last one. The preview names the bytes that come back.
func TestRule3_FullCopyStaysWhileNeeded(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 3, 8000)
	full, delta, last := c.next(), c.next(), c.next()
	// The same body is the full copy of an old session and sent again in a kept one.
	send(t, s, "a1", "old", daysAgo(60), full)
	send(t, s, "a2", "old", daysAgo(59), delta)
	send(t, s, "b1", "kept", daysAgo(40), full)
	send(t, s, "b2", "kept", daysAgo(10), last)
	if baseOf(db, sum(delta)) != sum(full) || baseOf(db, sum(last)) != sum(full) {
		t.Fatal("both later bodies must lean on the first")
	}
	// Calls are deleted by session, so the kept session's own first call is removed by hand.
	if _, err := db.Exec(`DELETE FROM exchanges WHERE request_id = 'b1'`); err != nil {
		t.Fatal(err)
	}
	size := func(path string) int64 {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	run := func(days int, want int64, files int) {
		t.Helper()
		plan, err := s.PlanPrune(t.Context(), cutoff(t, days))
		if err != nil {
			t.Fatal(err)
		}
		res := prune(t, s, days)
		if plan.BlobBytes != want || res.BlobBytes != want || plan.BlobFiles != files || res.BlobFiles != files {
			t.Errorf("older than %d: preview %d bytes in %d files, removed %d in %d; want %d in %d", days,
				plan.BlobBytes, plan.BlobFiles, res.BlobBytes, res.BlobFiles, want, files)
		}
		assertConsistent(t, dir, db)
		assertNoTrash(t, dir, db)
	}
	run(30, size(store.DeltaPathForTest(dir, sum(delta), sum(full))), 1)
	wantBodies(t, dir, full, last)
	run(5, size(blobPath(dir, sum(full)))+size(store.DeltaPathForTest(dir, sum(last), sum(full))), 2)
	if files := blobFiles(t, dir); len(files) != 0 {
		t.Errorf("files left: %v", files)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM whole_bodies`); n != 0 {
		t.Errorf("%d whole_bodies rows left", n)
	}
}

// Rule 5 (R5): a delta that cannot be written ends in a whole copy, and when nothing can be
// written the call is still kept.
func TestRule5_CallIsKeptWhateverFails(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 4, 8000)
	send(t, s, "r1", "k", pruneNow, c.next())
	writes := 0
	s.SetFileFaultForTest(func() error {
		if writes++; writes == 1 {
			return syscall.EIO
		}
		return nil
	})
	whole := c.next()
	send(t, s, "r2", "k", pruneNow.Add(time.Minute), whole)
	if baseOf(db, sum(whole)) != "" {
		t.Error("a failed delta must end in a whole copy")
	}
	s.SetFileFaultForTest(func() error { return syscall.ENOSPC })
	lost := c.next()
	send(t, s, "r3", "k", pruneNow.Add(2*time.Minute), lost)
	s.SetFileFaultForTest(nil)
	wantBodies(t, dir, whole)
	if _, err := openReader(t, dir).Content(sum(lost)); !errors.Is(err, store.ErrContentUnavailable) {
		t.Errorf("Content = %v, want ErrContentUnavailable", err)
	}
	// Sent again, it is healed.
	send(t, s, "r4", "k", pruneNow.Add(3*time.Minute), lost)
	wantBodies(t, dir, lost)
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges`); n != 4 {
		t.Errorf("%d calls stored, want 4", n)
	}
}

// AC1, AC3, AC4: a growing session is full copies with deltas on them, at most 25 calls to a
// group and no more bytes in its deltas than one delta past the full copy's size.
func TestDelta_Groups(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 5, 200).grown(300)
	var bodies [][]byte
	for i := range 45 {
		bodies = append(bodies, c.next())
		send(t, s, fmt.Sprintf("r%d", i), "k", pruneNow.Add(time.Duration(i)*time.Minute), bodies[i])
	}
	assertEveryBlobRowHasFile(t, dir, db)
	wantBodies(t, dir, bodies...)
	group, fulls := 0, 0
	var sizes, longest int64
	var fullSize int64
	for i, b := range bodies {
		fi, err := os.Stat(rowFile(dir, db, sum(b)))
		if err != nil {
			t.Fatal(err)
		}
		if baseOf(db, sum(b)) == "" {
			fulls++
			longest = max(longest, int64(group))
			group, sizes, fullSize = 1, 0, fi.Size()
			continue
		}
		if group++; group > 25 {
			t.Errorf("call %d is number %d of its group", i, group)
		}
		if sizes >= fullSize {
			t.Errorf("call %d: the group's deltas had %d bytes already, its full copy %d", i, sizes, fullSize)
		}
		sizes += fi.Size()
	}
	if longest != 25 {
		t.Errorf("the longest group has %d calls, want 25", longest)
	}
	if fulls > 4 {
		t.Errorf("%d full copies of 45 calls", fulls)
	}
}

// AC4, D3: after a delta of half the full copy's size or more the next body is whole.
func TestDelta_LargeDeltaClosesTheGroup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 6, 6000)
	first := c.next()
	c.msgs = append(c.msgs, c.text(30000))
	second, third := c.body(), c.next()
	for i, b := range [][]byte{first, second, third} {
		send(t, s, fmt.Sprintf("r%d", i), "k", pruneNow.Add(time.Duration(i)*time.Minute), b)
	}
	if baseOf(db, sum(second)) != sum(first) || baseOf(db, sum(third)) != "" {
		t.Errorf("bases %q, %q; want the second a delta and the third whole", baseOf(db, sum(second)), baseOf(db, sum(third)))
	}
	wantBodies(t, dir, first, second, third)
}

// AC3: conversations of one session that run side by side each lean on their own full copy.
func TestDelta_SubagentsFindTheirOwn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	chats := []*chat{newChat("main", 7, 6000), newChat("one", 8, 6000), newChat("two", 9, 6000)}
	owner := map[string]int{}
	n := 0
	for range 12 {
		for who, c := range chats {
			b := c.next()
			owner[sum(b)] = who
			send(t, s, fmt.Sprintf("r%d", n), "k", pruneNow.Add(time.Duration(n)*time.Second), b)
			if base := baseOf(db, sum(b)); base != "" && owner[base] != who {
				t.Errorf("call %d of %d leans on a full copy of %d", n, who, owner[base])
			}
			n++
		}
	}
	if d := count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NOT NULL`); d < 25 {
		t.Errorf("%d of %d calls are deltas", d, n)
	}
}

// AC4, AC5: what is stored whole: no session, no common part, too large for the window, and
// everything that is not a request body.
func TestDelta_StoredWhole(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 10, 6000)
	a, b := c.next(), c.next()
	send(t, s, "n1", "", pruneNow, a)
	send(t, s, "n2", "", pruneNow.Add(time.Minute), b)
	send(t, s, "s1", "k", pruneNow, c.next())
	send(t, s, "s2", "k", pruneNow.Add(time.Minute), noise(30000, 1))
	restore := store.SetDeltaLimitsForTest(40000, 25, 8)
	send(t, s, "l1", "large", pruneNow, c.next())
	send(t, s, "l2", "large", pruneNow.Add(time.Minute), c.next())
	restore()
	ex := exchange("resp", []byte("small"), c.next())
	ex.SessionKey, ex.Client = "k", "client-a"
	if err := s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NOT NULL`); n != 0 {
		t.Errorf("%d deltas, want none", n)
	}
}

// AC6, E2: the same body again writes nothing; with its delta missing it is healed; and a lost
// full copy that is stored again brings its deltas back.
func TestDelta_SentAgain(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	full, delta := deltaPair(t, s, db)
	before := blobFiles(t, dir)
	send(t, s, "again", "pair", pruneNow.Add(2*time.Minute), delta)
	if after := blobFiles(t, dir); len(after) != len(before) {
		t.Errorf("a retry left %d files, want %d", len(after), len(before))
	}

	if err := os.Remove(blobPath(dir, sum(full))); err != nil {
		t.Fatal(err)
	}
	if _, err := openReader(t, dir).Content(sum(delta)); !errors.Is(err, store.ErrContentUnavailable) {
		t.Fatalf("Content = %v, want ErrContentUnavailable", err)
	}
	send(t, s, "full again", "other", pruneNow, full)
	wantBodies(t, dir, full, delta)
	if baseOf(db, sum(delta)) != sum(full) {
		t.Error("the delta's row changed")
	}

	if err := os.Remove(store.DeltaPathForTest(dir, sum(delta), sum(full))); err != nil {
		t.Fatal(err)
	}
	send(t, s, "delta again", "pair", pruneNow.Add(3*time.Minute), delta)
	wantBodies(t, dir, full, delta)
	if baseOf(db, sum(delta)) != "" {
		t.Error("a body whose delta was lost must be stored whole")
	}
}

// E1: a cleanup removes the full copy between the choice and the insert: the body is stored
// whole, in the same write.
func TestDelta_FullCopyGoesBeforeTheInsert(t *testing.T) {
	defer store.SetPrunePauseForTest(0, 0)()
	dir := t.TempDir()
	s, _ := open(t, dir)
	other, _ := open(t, dir) // another process's cleanup
	db := rawDB(t, dir)
	c := newChat("x", 11, 8000)
	full, next := c.next(), c.next()
	send(t, s, "r1", "k", daysAgo(40), full)
	s.SetBeforeRowsHookForTest(func() error {
		if _, err := other.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
			t.Errorf("Prune: %v", err)
		}
		return nil
	})
	send(t, s, "r2", "k", pruneNow, next)
	s.SetBeforeRowsHookForTest(nil)
	if count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, sum(full)) != 0 {
		t.Fatal("the cleanup did not remove the full copy: the test proves nothing")
	}
	if baseOf(db, sum(next)) != "" {
		t.Error("the row leans on a full copy that is gone")
	}
	wantBodies(t, dir, next)
	// The delta file that was not used goes with the next cleanup.
	defer store.SetOrphanMinAgeForTest(-time.Hour)()
	prune(t, s, 30)
	assertNoTrash(t, dir, db)
	wantBodies(t, dir, next)
}

// Trap 1, AC7: a reader takes the row, the row is switched and the old file deleted: it reads
// the row again.
func TestDelta_ReaderMeetsTheSwitch(t *testing.T) {
	defer store.SetConvertPaceForTest(0, 0, 0)()
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	restore := store.SetDeltaLimitsForTest(16<<20, 25, 0)
	c := newChat("x", 12, 8000)
	bodies := [][]byte{c.next(), c.next()}
	for i, b := range bodies {
		send(t, s, fmt.Sprintf("r%d", i), "k", pruneNow.Add(time.Duration(i)*time.Minute), b)
	}
	restore()
	if _, err := db.Exec(`DELETE FROM whole_bodies`); err != nil {
		t.Fatal(err)
	}
	r := openReader(t, dir)
	once := false
	r.SetAfterRowForTest(func() {
		if !once {
			once = true
			if _, err := s.ConvertBodies(t.Context()); err != nil {
				t.Errorf("ConvertBodies: %v", err)
			}
		}
	})
	got, err := r.Content(sum(bodies[1]))
	if err != nil || !bytes.Equal(got, bodies[1]) {
		t.Errorf("Content = %d bytes, %v", len(got), err)
	}
	if baseOf(db, sum(bodies[1])) == "" {
		t.Error("the row was not switched: the test proves nothing")
	}
}

// D5: the two forms of one hash, and two deltas of it, never share a name; the trash folder
// keeps them apart too, and a name that is neither is not touched.
func TestDelta_NamesAreNotMixedUp(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	full, delta := deltaPair(t, s, db)
	names := map[string]bool{}
	for _, p := range []string{blobPath(dir, sum(delta)), store.DeltaPathForTest(dir, sum(delta), sum(full)),
		store.DeltaPathForTest(dir, sum(delta), sum([]byte("other"))), s.TrashPathForTest(sum(delta)),
		s.DeltaTrashPathForTest(sum(delta), sum(full)), s.DeltaTrashPathForTest(sum(delta), sum([]byte("other")))} {
		if names[p] {
			t.Errorf("%s is used twice", p)
		}
		names[p] = true
	}
	// A full file beside a delta row, and a delta file beside a whole row, are leftovers.
	stray := []string{blobPath(dir, sum(delta)), store.DeltaPathForTest(dir, sum(full), sum(delta)),
		store.DeltaPathForTest(dir, sum(delta), sum([]byte("other"))), filepath.Join(filepath.Dir(blobPath(dir, sum(full))), ".tmp-1")}
	mine := filepath.Join(dir, "blobs", "ab")
	_ = os.MkdirAll(mine, 0o700)
	mine = filepath.Join(mine, "notes.txt")
	for _, p := range append(stray, mine) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer store.SetOrphanMinAgeForTest(-time.Hour)()
	prune(t, s, 30)
	for _, p := range stray {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was left", p)
		}
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("a file that is not the store's was removed")
	}
	wantBodies(t, dir, full, delta)
}

// A file the row does not name is kept while the one it names is missing.
func TestDelta_SweepKeepsTheOnlyCopy(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	full, delta := deltaPair(t, s, db)
	if err := os.Remove(store.DeltaPathForTest(dir, sum(delta), sum(full))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blobPath(dir, sum(delta)), zstdBytes(t, delta), 0o600); err != nil {
		t.Fatal(err)
	}
	defer store.SetOrphanMinAgeForTest(-time.Hour)()
	prune(t, s, 30)
	if _, err := os.Stat(blobPath(dir, sum(delta))); err != nil {
		t.Errorf("the only copy of a body was removed: %v", err)
	}
}

func TestMigrate078_RewritesNoContent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _ := open(t, dir)
	c := newChat("x", 13, 6000)
	a := c.next()
	send(t, s, "r1", "k", pruneNow, a)
	_ = s.Close()
	toSchema9(t, dir)
	db := rawDB(t, dir)
	before := count(t, db, `SELECT COUNT(*) FROM content`)
	_ = db.Close()
	s, _ = open(t, dir)
	db = rawDB(t, dir)
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NULL`); n != before {
		t.Errorf("%d rows with no base, want %d", n, before)
	}
	wantBodies(t, dir, a)
	// A full copy that a delta leans on cannot be deleted, whatever asks for it.
	send(t, s, "r2", "k", pruneNow.Add(time.Minute), c.next())
	if _, err := db.Exec(`PRAGMA foreign_keys = ON; DELETE FROM exchanges; DELETE FROM content WHERE hash = ?`, sum(a)); err == nil {
		t.Error("the database let a full copy go that a delta needs")
	}
}

// toSchema9 makes the closed store at dir what 1.3.0 left: no step 10.
func toSchema9(t testing.TB, dir string) {
	t.Helper()
	toSchema10(t, dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{`DROP TABLE whole_bodies`, `DROP INDEX content_base`, `ALTER TABLE content DROP COLUMN base`, `PRAGMA user_version = 9`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func zstdBytes(t testing.TB, b []byte) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	return enc.EncodeAll(b, nil)
}
