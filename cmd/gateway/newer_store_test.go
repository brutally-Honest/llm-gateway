package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/startup"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 075 AC22: a gateway that finds a store of a newer version does not start, and its log and
// the record doctor reads say why, with both schema numbers and what to do.
func TestStore_NewerSchemaSaysWhy(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	seedPrune(t, dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	inTempDir(t, nil)
	env := map[string]string{"GATEWAY_CAPTURE_DIR": dir, "XDG_STATE_HOME": state, "INVOCATION_ID": "a", "SYSTEMD_EXEC_PID": "42"}
	var out syncBuffer
	code := run(t.Context(), deps{stdout: &out, lookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		getpid: func() int { return 42 }, sleep: func(context.Context, time.Duration) {}})
	if code != exitRuntime {
		t.Fatalf("exit %d", code)
	}
	path, _ := startup.Path(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	rec, err := startup.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"log": out.String(), "record": rec.Error} {
		for _, want := range []string{"cannot open store", "a newer gateway wrote this store", "version 999", "install the newer version again", "before the upgrade"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q: %s", where, want, text)
			}
		}
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("the store changed: %d exchanges", n)
	}
}
