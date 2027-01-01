package install

import (
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 078 AC13: doctor says one line about making older calls smaller, and it never warns or fails.
func TestDoctorOlderCalls(t *testing.T) {
	f := installed(t)
	line := func() (out []Result) {
		for _, r := range Diagnose(f.env, testClient()) {
			if r.ID == "older-calls" {
				out = append(out, r)
			}
		}
		return out
	}
	if got := line(); len(got) != 0 {
		t.Fatalf("a line with no store: %+v", got)
	}
	dir := paths(f.env, testClient()).DataDir
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got := line()
	if len(got) != 1 || got[0].Level != Pass || got[0].Detail != "nothing left to make smaller" || got[0].Fix != "" {
		t.Errorf("%+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, store.DBName), []byte("not a database, long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := line(); len(got) != 0 {
		t.Errorf("an unreadable store is the Store check's to report: %+v", got)
	}
}
