package store_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 070 AC13, E8: the file change reads give one row per stored change, in folder, path and time
// order, and show nothing of a session a running cleanup has marked.
func TestFileChanges_OrderedAndHidden(t *testing.T) {
	w := &twin{t: t, adir: t.TempDir(), bdir: t.TempDir()}
	w.a, _ = open(t, w.adir)
	w.session(twinOld, "old", daysAgo(40), w.a)
	w.session(twinKeep, "keep", daysAgo(1), w.a)
	r := openReader(t, w.adir).WithContext(t.Context())

	read := func(rows []store.FileChangeRow, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, f := range rows {
			out += fmt.Sprintf("%s:%s:%s:%s ", f.SessionKey, f.Root, f.Path, f.Change)
		}
		return out
	}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	// connections are no file changes
	check("all", read(r.FileChanges(0)), "keep:/w:/w/keep:modified old:/w:/w/old:modified ")
	check("since", read(r.FileChanges(daysAgo(2).UnixNano())), "keep:/w:/w/keep:modified ")
	check("path", read(r.FileChangesOfPath("/w/old")), "old:/w:/w/old:modified ")
	check("unknown path", read(r.FileChangesOfPath("/w/none")), "")

	ofSession := func(path string) int {
		t.Helper()
		rows, err := r.SessionFileEffects(twinOld, path)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if ofSession("/w/old") != 1 || ofSession("/w/keep") != 0 {
		t.Errorf("a session's rows of a path: %d and %d", ofSession("/w/old"), ofSession("/w/keep"))
	}

	w.a.SetPruneStepForTest(func(step string) error {
		if step == "mark-commit" {
			return errors.New("stop after the mark")
		}
		return nil
	})
	if _, err := w.a.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err == nil {
		t.Fatal("the run did not stop")
	}
	check("all, marked", read(r.FileChanges(0)), "keep:/w:/w/keep:modified ")
	check("path, marked", read(r.FileChangesOfPath("/w/old")), "")
	if n := ofSession("/w/old"); n != 0 {
		t.Errorf("a marked session's rows = %d", n)
	}
}
