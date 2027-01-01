package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/install"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// AC3: a bad --keep-days is refused before anything runs.
func TestInstallKeepDaysFlagRefused(t *testing.T) {
	for _, v := range []string{"0", "-1", "36501", "30d", ""} {
		var out syncBuffer
		code := run(t.Context(), deps{args: []string{"install", "--keep-days", v}, stdout: &out,
			lookupEnv: func(string) (string, bool) { return "", false }, installEnv: &install.Env{}})
		if code != install.ExitUsage || !strings.Contains(out.String(), "from 1 to 36500, or forever") {
			t.Errorf("%q: exit %d: %s", v, code, out.String())
		}
	}
}

// AC5: install's look at a store counts what would go and writes nothing in the database.
func TestPlanStore(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	db := filepath.Join(dir, store.DBName)
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	p, err := planStore(dir, 30)
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 2 || p.Sessions != 1 || p.Calls != 3 || !p.Deletes {
		t.Errorf("%+v", p)
	}
	if p, err = planStore(dir, 0); err != nil || p.Total != 2 || p.Deletes {
		t.Errorf("%+v %v", p, err)
	}
	after, err := os.ReadFile(db)
	if err != nil || string(after) != string(before) {
		t.Errorf("the database changed (%v)", err)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d", n)
	}
}
