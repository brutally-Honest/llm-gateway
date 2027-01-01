package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// storageStore is a store with two request bodies in files: one whole, one a delta against it.
func storageStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	body := strings.Repeat("a made-up message of the conversation. ", 400)
	for i := range 2 {
		b := fmt.Appendf(nil, "%s %d", body, i)
		start := time.Unix(int64(1000+i), 0)
		if err := s.SaveExchange(t.Context(), &core.Exchange{RequestID: fmt.Sprintf("r%d", i), PrincipalID: core.PrincipalLocal,
			Protocol: "anthropic", Client: "claude-code", Method: "POST", Path: "/v1/messages", Status: 200, SessionKey: "s",
			Start: start, End: start.Add(time.Second), Request: core.Body{Chunks: [][]byte{b}, Size: int64(len(b))}}); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func storageSQL(t *testing.T, dir, q string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

type storageAnswer struct {
	Format    string                `json:"format"`
	Version   int                   `json:"version"`
	Total     int64                 `json:"total"`
	Database  int64                 `json:"database"`
	Blobs     int64                 `json:"blobs"`
	BlobFiles int                   `json:"blob_files"`
	Convert   observability.Smaller `json:"convert"`
}

// storageRun runs `gateway storage --json` on dir, asking the gateway at addr.
func storageRun(t *testing.T, dir, addr string, args ...string) (int, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := runStorage(t.Context(), deps{args: append([]string{"storage"}, args...), stdout: &out, stderr: &errs, stdin: noRead{t},
		lookupEnv: func(k string) (string, bool) {
			switch k {
			case "GATEWAY_CAPTURE_DIR":
				return dir, true
			case "GATEWAY_LISTEN_ADDR":
				return addr, true
			}
			return "", false
		}})
	return code, out.String()
}

func storageJSONOf(t *testing.T, dir, addr string) storageAnswer {
	t.Helper()
	code, out := storageRun(t, dir, addr, "--json")
	var a storageAnswer
	if err := json.Unmarshal([]byte(out), &a); err != nil || code != exitOK {
		t.Fatalf("%d %q: %v", code, out, err)
	}
	if a.Format != "llm-gateway.storage" || a.Version != 1 || a.Total <= 0 || a.Total < a.Database+a.Blobs || a.BlobFiles == 0 {
		t.Fatalf("the split is wrong: %s", out)
	}
	return a
}

func progressOf(p observability.Smaller) string {
	if p.Done == nil || p.Total == nil {
		return p.State
	}
	return fmt.Sprintf("%s %d/%d %s", p.State, *p.Done, *p.Total, p.Waiting)
}

// 078 AC13: the command gives the split and the progress with the gateway stopped or running,
// takes a running gateway's word only for the same store, and gives the split of a store that
// is not upgraded yet.
func TestStorage_SplitAndProgress(t *testing.T) {
	dir := storageStore(t)
	var live observability.Convert
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(observability.Health{Status: "ok", Convert: &live})
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	check := func(what, addr, want string) {
		t.Helper()
		if got := progressOf(storageJSONOf(t, dir, addr).Convert); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}

	check("stopped, nothing left", refusedAddr, "done 2/2 ")
	storageSQL(t, dir, "DELETE FROM whole_bodies") // as stored before the upgrade
	check("stopped, one left", refusedAddr, "not_running 1/2 ")

	live = observability.Convert{Running: true, Done: 7, Total: 9, Store: keepdays.PathID(dir)}
	check("running", addr, "running 7/9 ")
	live.Waiting = store.WaitRecording
	check("waiting", addr, "waiting 7/9 recording")
	live.Store = keepdays.PathID(t.TempDir())
	check("a gateway on another store", addr, "not_running 1/2 ")

	code, out := storageRun(t, dir, refusedAddr)
	for _, want := range []string{"used on disk", "Sessions, calls and events (database)", "Larger content, kept as files (2)",
		"Free space the database can reuse", "Older calls: not making older calls smaller now, 1 of 2 done"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("text lacks %q: %d %s", want, code, out)
		}
	}

	storageSQL(t, dir, "PRAGMA user_version = 9")
	check("not upgraded", refusedAddr, "unknown")
}

// 078 AC13: a failure is one error document with a stable code, as of the other read commands.
func TestStorage_Errors(t *testing.T) {
	good := storageStore(t)
	newer := storageStore(t)
	storageSQL(t, newer, "PRAGMA user_version = 999")
	for _, c := range []struct {
		name, dir string
		args      []string
		code      string
		exit      int
	}{
		{"an argument", good, []string{"x", "--json"}, readErrUsage, exitConfig},
		{"no store", filepath.Join(good, "absent"), []string{"--json"}, readErrNoStore, exitRuntime},
		{"a newer store", newer, []string{"--json"}, readErrStore, exitRuntime},
	} {
		code, out := storageRun(t, c.dir, refusedAddr, c.args...)
		var doc struct {
			Error struct{ Code string }
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != c.exit || doc.Error.Code != c.code {
			t.Errorf("%s: %d %s", c.name, code, out)
		}
	}
	if readCommand("storage") == nil {
		t.Error("gateway storage is not a command")
	}
}
