package store_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// oldStore79 is a store of an older gateway with every kind of call, and the list of each.
// The first test that asks makes it, and each gets a copy.
func oldStore79(t *testing.T, schema int) (dir string, k *talker) {
	t.Helper()
	fast(t)
	oldStoresMu.Lock()
	defer oldStoresMu.Unlock()
	made, ok := oldStores[schema]
	if !ok {
		dir := t.TempDir()
		if seed, ok := oldStores[0]; ok {
			writeTree(t, dir, seed.files)
			made.k = seed.k
		} else {
			s, _ := open(t, dir)
			made.k = newTalker(t, s)
			everyKind(made.k)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			oldStores[0] = madeStore{files: readTree(t, dir), k: made.k}
		}
		switch schema {
		case 9:
			toSchema9(t, dir)
		case 10:
			toSchema10(t, dir)
		}
		made.files = readTree(t, dir)
		oldStores[schema] = made
	}
	dir = t.TempDir()
	writeTree(t, dir, made.files)
	return dir, &talker{t: t, n: made.k.n, want: maps.Clone(made.k.want), order: slices.Clone(made.k.order)}
}

type madeStore struct {
	files map[string][]byte
	k     *talker
}

var (
	oldStoresMu sync.Mutex
	oldStores   = map[int]madeStore{}
)

// readTree is every file under dir, and writeTree puts them in another folder.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		out[rel] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeTree(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for rel, b := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// dump is a hash of every row of every table of the store, and its schema.
func dump(t *testing.T, dir string) string {
	t.Helper()
	db := rawDB(t, dir)
	h := sha256.New()
	_, _ = fmt.Fprintln(h, userVersion(t, db))
	var names []string
	rows, err := db.Query(`SELECT name || sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintln(h, s)
	}
	_ = rows.Close()
	rows, err = db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		names = append(names, s)
	}
	_ = rows.Close()
	for _, n := range names {
		rows, err := db.Query(`SELECT * FROM "` + n + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			_, _ = fmt.Fprintf(h, "%s %#v\n", n, vals)
		}
		_ = rows.Close()
	}
	_ = db.Close()
	return fmt.Sprintf("%x", h.Sum(nil))
}

// padded adds 30 MB to the store, more than SQLite keeps in memory.
func padded(t *testing.T, dir string) {
	t.Helper()
	db := rawDB(t, dir)
	if _, err := db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v + 1 FROM n WHERE v < 500)
		INSERT INTO content (hash, size, location, data) SELECT 'pad' || v, 40000, 'inline', randomblob(40000) FROM n`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
}

func pending(t *testing.T, db *sql.DB) bool {
	t.Helper()
	return count(t, db, `SELECT rewrite FROM prune_state`) == 1
}

// Rule 3 (R3), R1: a store of 1.3.0 and one of 078 are upgraded, and every call has the same
// list; a call stored after it shares as well, and a cleanup of all of it leaves nothing.
func TestListsRule3_OldStoresAreUpgraded(t *testing.T) {
	t.Parallel()
	for _, schema := range []int{9, 10} {
		t.Run(fmt.Sprint(schema), func(t *testing.T) {
			t.Parallel()
			dir, k := oldStore79(t, schema)
			db := rawDB(t, dir)
			rowsBefore := count(t, db, `SELECT COUNT(*) FROM events`)
			if _, err := db.Exec(`DELETE FROM event_content WHERE request_id = 'k0003'; INSERT OR IGNORE INTO prune_pending (hash) SELECT request_body FROM exchanges WHERE request_id LIKE 'unparsed%' UNION SELECT response_body FROM exchanges WHERE request_id LIKE 'unparsed%';
				DELETE FROM exchanges WHERE request_id LIKE 'unparsed%'`); err != nil {
				t.Fatal(err)
			}
			ids := `SELECT group_concat(rowid || request_id) FROM (SELECT rowid, request_id FROM exchanges ORDER BY rowid)`
			var before, after string
			if err := db.QueryRow(ids).Scan(&before); err != nil {
				t.Fatal(err)
			}
			_ = db.Close()

			s, _ := open(t, dir)
			k.s = s
			if n := k.check(dir); n != len(k.order) {
				t.Errorf("%d of %d calls are there", n, len(k.order))
			}
			db = rawDB(t, dir)
			if n := count(t, db, `SELECT COUNT(*) FROM events`); n > rowsBefore/2 {
				t.Errorf("%d rows after the upgrade, %d before", n, rowsBefore)
			}
			if pending(t, db) || count(t, db, `PRAGMA freelist_count`) != 0 {
				t.Error("the file was not made smaller")
			}
			if err := db.QueryRow(ids).Scan(&after); err != nil || after != before {
				t.Errorf("the upgrade changed row ids: %v", err)
			}
			if n := count(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name IN ('events_old', 'events_content', 'events_shared')`); n != 2 {
				t.Errorf("%d of the index and the trigger are there", n)
			}
			assertConsistent(t, dir, db)
			c := newConvo("new", 50, 20)
			k.say("s1", pruneNow, c)
			if src, _ := sourceOf(t, db, k.say("s1", pruneNow.Add(time.Second), c)); src == "" {
				t.Error("a new call does not share")
			}
			k.check(dir)
			// The call with no references written is indexed first, from its whole list.
			if _, err := s.Prune(t.Context(), pruneNow.Add(time.Hour), store.PruneOptions{}); !errors.Is(err, store.ErrOlderWriter) {
				t.Fatalf("Prune = %v, want the call with no references found", err)
			}
			assertConsistent(t, dir, db)
			if _, err := s.Prune(t.Context(), pruneNow.Add(time.Hour), store.PruneOptions{}); err != nil {
				t.Fatal(err)
			}
			if n := count(t, db, `SELECT (SELECT COUNT(*) FROM events) + (SELECT COUNT(*) FROM event_shares) + (SELECT COUNT(*) FROM content)`); n != 0 {
				t.Errorf("%d rows left after everything was deleted", n)
			}
		})
	}
}

// The schema of an upgraded store is that of a new one, to the letter.
func TestUpgrade_SchemaIsThatOfANewStore(t *testing.T) {
	t.Parallel()
	schema := func(dir string) []string {
		rows, err := rawDB(t, dir).Query(`SELECT name || ': ' || sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY name`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	dir, _ := oldStore79(t, 10)
	_, _ = open(t, dir)
	fresh := t.TempDir()
	s, err := store.OpenWith(t.Context(), fresh, zap.NewNop(), store.OpenOptions{Progress: func(p store.UpgradeProgress) {
		t.Errorf("a new store is upgraded: %s", p.Words())
	}})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if a, b := schema(dir), schema(fresh); !slices.Equal(a, b) {
		t.Errorf("upgraded:\n%s\nnew:\n%s", strings.Join(a, "\n"), strings.Join(b, "\n"))
	}
}

// Rule 3 (R3): any difference between a call's new list and its old rows ends the upgrade, names
// the call and changes nothing.
func TestListsRule3_ADifferenceChangesNothing(t *testing.T) {
	dir, k := oldStore79(t, 10)
	before := dump(t, dir)
	for name, q := range map[string]string{
		"a payload":         `UPDATE events SET payload = payload || ' ' WHERE request_id = 'k0020' AND seq = 0`,
		"a shared payload":  `UPDATE events SET payload = payload || ' ' WHERE request_id = (SELECT source FROM event_shares WHERE request_id = 'k0020') AND seq = 2`,
		"null is not empty": `UPDATE events SET tool_call_id = '' WHERE request_id = 'k0020' AND seq = 0`,
		"a missing row":     `DELETE FROM events WHERE request_id = 'k0020' AND seq = 0`,
		"a shorter share":   `UPDATE event_shares SET up_to = up_to - 1 WHERE request_id = 'k0020'`,
		"a longer share":    `UPDATE event_shares SET up_to = up_to + 1 WHERE request_id = 'k0020'`,
		"an extra row":      `INSERT INTO events SELECT request_id, seq + 1, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload FROM events WHERE request_id = 'k0020' ORDER BY seq DESC LIMIT 1`,
		"a row twice": `INSERT INTO events SELECT 'k0020', seq, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload
			FROM events WHERE request_id = (SELECT source FROM event_shares WHERE request_id = 'k0020') AND seq = 1`,
		"another call's row": `UPDATE event_shares SET source = (SELECT request_id FROM events WHERE seq = 1 AND request_id NOT IN (SELECT request_id FROM event_shares)
			AND payload <> (SELECT payload FROM events e JOIN event_shares s ON s.source = e.request_id WHERE s.request_id = 'k0020' AND e.seq = 1) LIMIT 1) WHERE request_id = 'k0020'`,
		"an old row of no call": `PRAGMA defer_foreign_keys = ON; INSERT INTO events_old SELECT 'nobody', seq, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload
			FROM events_old WHERE request_id = 'k0020' AND seq = 0`,
	} {
		restore := store.SetUpgradeStepForTest(func(step string, tx store.UpgradeQuerierForTest) error {
			if step != "shared" {
				return nil
			}
			r, err := tx.ExecContext(context.Background(), q)
			if err != nil {
				return fmt.Errorf("the test's change: %w", err)
			}
			if n, _ := r.RowsAffected(); n == 0 {
				return errors.New("the test's change changed nothing")
			}
			return nil
		})
		s, err := store.Open(dir, zap.NewNop())
		restore()
		if err == nil {
			_ = s.Close()
			t.Fatalf("%s: the upgrade went through", name)
		}
		if strings.Contains(err.Error(), "the test's change") || !strings.Contains(err.Error(), "nothing was changed") ||
			name != "an old row of no call" && !strings.Contains(err.Error(), "call k00") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if dump(t, dir) != before {
		t.Fatal("a refused upgrade changed the store")
	}
	k.s, _ = open(t, dir)
	k.check(dir)
}

var upgradeSteps = []string{"sharing", "shared", "compared", "replaced", "rewrite", "rewritten"}

// Rule 4 (R4): an error, a full disk or the end of the program's context at any step leaves the
// old store or the new one, whole; the next start does the rest.
func TestListsRule4_StopAtEveryStepOfTheUpgrade(t *testing.T) {
	dumps := map[int]string{} // of the old stores, by schema
	for i, step := range upgradeSteps {
		for _, how := range []string{"error", "cancel"} {
			if how == "error" && (step == "sharing" || step == "compared") {
				continue // the same transaction as the two beside them
			}
			t.Run(step+" "+how, func(t *testing.T) {
				dir, k := oldStore79(t, 9+i%2)
				first := i < 4 // step 1, one transaction
				before, ok := dumps[9+i%2]
				if first && !ok {
					before = dump(t, dir)
					dumps[9+i%2] = before
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				seen := map[string]bool{}
				restore := store.SetUpgradeStepForTest(func(name string, _ store.UpgradeQuerierForTest) error {
					seen[name] = true
					if name != step {
						return nil
					}
					if how == "cancel" {
						cancel()
						return nil
					}
					return errors.New("database or disk is full")
				})
				s, err := store.OpenWith(ctx, dir, zap.NewNop(), store.OpenOptions{})
				restore()
				if !seen[step] {
					t.Fatalf("there is no step %s", step)
				}
				switch {
				case first && err == nil:
					t.Fatal("the stopped upgrade gave a store")
				case first:
					if dump(t, dir) != before {
						t.Fatal("the store changed")
					}
				case how == "error" && err != nil:
					t.Fatalf("a file that stays large keeps the gateway from starting: %v", err)
				}
				if err == nil {
					if how == "error" {
						k.check(dir)
					}
					_ = s.Close()
				}
				if !first {
					db := rawDB(t, dir)
					if !pending(t, db) {
						t.Error("the store forgot that its file is still to be made smaller")
					}
					_ = db.Close()
				}
				s, _ = open(t, dir)
				db := rawDB(t, dir)
				if pending(t, db) || count(t, db, `PRAGMA freelist_count`) != 0 {
					t.Error("the next start did not finish")
				}
				if n := k.check(dir); n != len(k.order) {
					t.Errorf("%d of %d calls are there", n, len(k.order))
				}
				if how == "error" {
					assertConsistent(t, dir, db)
				}
				_ = s.Close()
			})
		}
	}
}

// The helper process: it opens the store in LLMGW_UPGRADE_HELPER and prints each step.
func TestUpgradeHelperProcess(t *testing.T) {
	dir := os.Getenv("LLMGW_UPGRADE_HELPER")
	if dir == "" {
		t.Skip("helper process only")
	}
	store.SetUpgradeStepForTest(func(name string, _ store.UpgradeQuerierForTest) error {
		fmt.Println("step", name)
		return nil
	})
	if _, err := store.Open(dir, zap.NewNop()); err != nil {
		fmt.Println("error", err)
		os.Exit(2)
	}
	fmt.Println("step opened")
	time.Sleep(time.Minute)
}

// Rule 4 (R4): a process killed anywhere in the upgrade, also in the middle of the rewrite, loses
// nothing and leaves no file behind.
func TestListsRule4_KilledInTheUpgrade(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns processes")
	}
	t.Parallel()
	dir, k := oldStore79(t, 10)
	padded(t, dir) // so the rewrite takes a while
	old, err := os.ReadFile(filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(79, 4))
	for _, step := range []string{"sharing", "compared", "replaced", "rewrite", "rewrite", "rewritten", "opened"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, store.DBName), old, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeHelperProcess$", "-test.count=1")
		cmd.Env = append(os.Environ(), "LLMGW_UPGRADE_HELPER="+dir)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		late := time.Duration(rng.IntN(80)) * time.Millisecond
		buf := make([]byte, 4096)
		for said := ""; !strings.Contains(said, "step "+step+"\n"); {
			n, err := out.Read(buf)
			said += string(buf[:n])
			if err != nil {
				t.Fatalf("killed at %s: the helper ended: %s", step, said)
			}
		}
		time.Sleep(late)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()

		s, _ := open(t, dir)
		if n := k.check(dir); n != len(k.order) {
			t.Errorf("killed %v after %s: %d of %d calls are there", late, step, n, len(k.order))
		}
		db := rawDB(t, dir)
		if pending(t, db) {
			t.Errorf("killed after %s: the next start did not finish", step)
		}
		_ = db.Close()
		_ = s.Close()
		if left, _ := filepath.Glob(filepath.Join(dir, "etilqs_*")); len(left) > 0 {
			t.Errorf("killed after %s: left %v", step, left)
		}
	}
}

// AC9: with too little room nothing starts, and what is missing is said; with room for step 1
// only, the store is upgraded and its file waits for the next start.
func TestUpgrade_FreeSpace(t *testing.T) {
	dir, k := oldStore79(t, 10)
	before := dump(t, dir)
	free := uint64(1 << 20)
	t.Cleanup(store.SetFreeSpaceForTest(func(string) (uint64, error) { return free, nil }))
	_, err := store.Open(dir, zap.NewNop())
	var room *store.NoRoomError
	if !errors.As(err, &room) || room.Free != free || room.Need < 16<<20 {
		t.Fatalf("Open with 1 MiB free = %v", err)
	}
	if !strings.Contains(room.Reason(), "needs about 0.0 GiB") || dump(t, dir) != before {
		t.Errorf("%s; changed: %v", room.Reason(), dump(t, dir) != before)
	}
	t.Cleanup(store.SetUpgradeStepForTest(func(name string, _ store.UpgradeQuerierForTest) error {
		if name == "replaced" {
			free = 1 << 20
		}
		return nil
	}))
	free = 1 << 40
	s, logs := open(t, dir)
	k.s = s
	k.check(dir)
	if len(withMsg(logs.lines(t), "the store is upgraded and complete, but its file")) != 1 {
		t.Error("the log does not say that the file is still large")
	}
	need, err := openReader(t, dir).WithContext(t.Context()).FileToShrink()
	if err != nil || need < 16<<20 {
		t.Errorf("FileToShrink = %v, %v", need, err)
	}
	_ = s.Close()
	free = 1 << 40
	// A command beside the gateway leaves the file alone.
	if s, err = store.OpenWith(t.Context(), dir, zap.NewNop(), store.OpenOptions{NoUpgrade: true}); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if !store.StartWrites(t.Context(), dir) {
		t.Error("a command made the file smaller, or the next start would not")
	}
	s, _ = open(t, dir)
	_ = s.Close()
	if pending(t, rawDB(t, dir)) {
		t.Error("the next start did not finish")
	}
}

// openTemp is the unnamed temporary files the process has open, by their folder (Linux only).
func openTemp() (dirs []string) {
	fds, _ := os.ReadDir("/proc/self/fd")
	for _, fd := range fds {
		if to, err := os.Readlink("/proc/self/fd/" + fd.Name()); err == nil && strings.HasSuffix(to, " (deleted)") {
			dirs = append(dirs, filepath.Dir(to))
		}
	}
	return dirs
}

// AC10: SQLite's temporary file of the rewrite is made in the store's folder. On Linux it never
// has a name there, so it is looked for among the open files; elsewhere a file that is made and
// removed changes the folder's time.
func TestUpgrade_TemporaryFilesAreInTheStoresFolder(t *testing.T) {
	dir, _ := oldStore79(t, 10)
	padded(t, dir)
	left := filepath.Join(dir, "etilqs_0123456789abcdef")
	if err := os.WriteFile(left, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	checked, found := false, false
	quit, looked := make(chan struct{}), make(chan struct{})
	t.Cleanup(store.SetUpgradeStepForTest(func(name string, _ store.UpgradeQuerierForTest) error {
		switch name {
		case "rewrite":
			go func() {
				defer close(looked)
				for {
					select {
					case <-quit:
						return
					case <-time.After(time.Millisecond):
						found = found || slices.Contains(openTemp(), dir)
					}
				}
			}()
			return os.Chtimes(dir, past, past)
		case "rewritten":
			fi, err := os.Stat(dir)
			if err != nil {
				return err
			}
			close(quit)
			<-looked
			if runtime.GOOS == "linux" && !found || runtime.GOOS != "linux" && fi.ModTime().Equal(past) {
				t.Error("no temporary file was made in the store's folder")
			}
			checked = true
		}
		return nil
	}))
	_, _ = open(t, dir)
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the leftover of a stopped upgrade is still there: %v", err)
	}
	if !checked {
		t.Error("the file was not rewritten")
	}
}

// AC11, E3: while a store is upgraded a reader and a command say so, and a second program that
// opens it waits and then has a whole store.
func TestUpgrade_OthersMeanwhile(t *testing.T) {
	dir, k := oldStore79(t, 10)
	if _, err := store.OpenReader(dir); !errors.Is(err, store.ErrOldSchema) || errors.Is(err, store.ErrUpgrading) {
		t.Errorf("OpenReader before the upgrade = %v", err)
	}
	t.Cleanup(store.SetProgressEveryForTest(time.Millisecond))
	waiting, second := make(chan struct{}), make(chan error, 1)
	started := false
	t.Cleanup(store.SetUpgradeStepForTest(func(name string, _ store.UpgradeQuerierForTest) error {
		if name != "compared" || started {
			return nil
		}
		started = true
		if _, err := store.OpenReader(dir); !errors.Is(err, store.ErrUpgrading) || !strings.Contains(err.Error(), "being upgraded now") {
			t.Errorf("OpenReader during the upgrade = %v", err)
		}
		if _, err := store.OpenWith(t.Context(), dir, zap.NewNop(), store.OpenOptions{NoUpgrade: true}); !errors.Is(err, store.ErrUpgrading) {
			t.Errorf("a command that must not upgrade got %v", err)
		}
		go func() {
			said := false
			s, err := store.OpenWith(context.Background(), dir, zap.NewNop(), store.OpenOptions{Progress: func(p store.UpgradeProgress) {
				if p.Step == store.UpgradeWait && !said {
					said = true
					close(waiting)
				}
			}})
			if err == nil {
				err = s.Close()
			}
			second <- err
		}()
		<-waiting
		return nil
	}))
	s, _ := open(t, dir)
	if err := <-second; err != nil {
		t.Errorf("the second program: %v", err)
	}
	k.s = s
	k.check(dir)
}

// The progress goes forward, names each step once in order, and ends; its words are plain.
func TestUpgrade_Progress(t *testing.T) {
	dir, _ := oldStore79(t, 10)
	t.Cleanup(store.SetProgressEveryForTest(0))
	var steps []string
	var last store.UpgradeProgress
	s, err := store.OpenWith(t.Context(), dir, zap.NewNop(), store.OpenOptions{Progress: func(p store.UpgradeProgress) {
		if p.Step != last.Step {
			steps = append(steps, p.Step)
		} else if p.Done < last.Done {
			t.Errorf("%s went back from %d to %d", p.Step, last.Done, p.Done)
		}
		if p.Done > p.Total {
			t.Errorf("%+v", p)
		}
		last = p
	}})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if want := []string{store.UpgradeShare, store.UpgradeCompare, store.UpgradeFinish, store.UpgradeRewrite}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	p := store.UpgradeProgress{Step: store.UpgradeCompare, Done: 1, Total: 4, Elapsed: 90 * time.Second}
	if got := p.Words(); got != "step 2 of 4, comparing every call with its old form, 25%, 1m30s so far" {
		t.Errorf("Words = %q", got)
	}
}
