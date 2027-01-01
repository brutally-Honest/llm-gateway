package main

import (
	"database/sql"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

func schemaOf(t *testing.T, dir string) (v int) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Spec 079 AC10, AC11: a command leaves the upgrade to the gateway and says so; the gateway
// upgrades the store before it listens, with each step in its log.
func TestRun_UpgradesAnOlderStore(t *testing.T) {
	dir := unpack(t, "testdata/store_v1_3_0.tar.gz")
	code, _, stderr := pruneRun(t, dir, "", false, "--older-than", "30d", "--yes")
	if code != exitRuntime || !strings.Contains(stderr, "start the gateway once to upgrade it") {
		t.Errorf("prune on an old store: exit %d, %s", code, stderr)
	}
	if v := schemaOf(t, dir); v != 9 {
		t.Fatalf("prune upgraded the store to %d", v)
	}
	inTempDir(t, nil)
	g := startGateway(t, options{env: map[string]string{"GATEWAY_CAPTURE_DIR": dir}})
	g.waitLine("gateway started")
	g.stop()
	if v := schemaOf(t, dir); v < 11 {
		t.Errorf("the gateway left the store at %d", v)
	}
	log := g.stdout.String()
	at := 0
	for _, want := range []string{"step 1 of 4", "step 2 of 4", "step 3 of 4", "step 4 of 4", "gateway started"} {
		i := strings.Index(log[at:], want)
		if i < 0 {
			t.Fatalf("%q is not in the log, or comes too early:\n%s", want, log)
		}
		at += i
	}
}

// A second gateway leaves the store alone when its address is taken: the one that has it would lose
// the calls it gets while the store is upgraded.
func TestRun_NoUpgradeUnderARunningGateway(t *testing.T) {
	dir := unpack(t, "testdata/store_v1_3_0.tar.gz")
	inTempDir(t, nil)
	g := startGateway(t, options{env: map[string]string{"GATEWAY_CAPTURE_DIR": dir}, listenErr: syscall.EADDRINUSE})
	if code := g.wait(); code != exitRuntime {
		t.Errorf("exit %d", code)
	}
	g.waitLine("cannot bind")
	if v := schemaOf(t, dir); v != 9 {
		t.Errorf("the store was upgraded to %d", v)
	}
}
