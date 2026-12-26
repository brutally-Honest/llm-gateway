package store

import (
	"strings"
	"testing"

	"go.uber.org/zap"
)

// 070 AC20: the file change reads walk the index of file changes, never the whole effects table.
// (One file's changes are then sorted within each folder, which is a handful of rows.)
func TestFileChangeQueries_UseTheFileIndex(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	r, err := OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for _, cond := range []string{fileChangedSince, ` AND path = ?`} {
		rows, err := r.db.Query("EXPLAIN QUERY PLAN "+fileChangeSelect+cond+fileChangeOrder, 0)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		if all := strings.Join(plan, "; "); !strings.Contains(all, "effects_file_changes") {
			t.Errorf("%s: plan %q", cond, all)
		}
	}
}
