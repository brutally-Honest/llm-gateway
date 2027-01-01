package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// unsettle forgets which bodies of the store in dir were looked at.
func unsettle(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("PRAGMA busy_timeout = 5000; DELETE FROM whole_bodies"); err != nil {
		t.Fatal(err)
	}
}

// 078 AC12: /api/storage gives the progress only while older calls are being made smaller, also
// while that waits.
func TestStorage_ProgressOnlyWhileConverting(t *testing.T) {
	e := newPruneEnv(t)
	read := func() (c *struct {
		State, Waiting string
		Done, Total    *int
	}) {
		t.Helper()
		rec := e.do(req{method: "GET", path: "/api/storage"})
		var out map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 || out["total"] == nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if raw, ok := out["convert"]; ok {
			if err := json.Unmarshal(raw, &c); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	if c := read(); c != nil {
		t.Fatalf("progress with no conversion: %+v", c)
	}
	save := func(id string, n int) {
		body := fmt.Appendf(nil, "%08192d", n)
		ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "c",
			Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: "big", Start: e.clock,
			End: e.clock, Request: core.Body{Chunks: [][]byte{body}, Size: int64(len(body))}}
		if err := e.s.SaveExchange(t.Context(), ex); err != nil {
			t.Error(err)
		}
	}
	save("big-0", 0)
	unsettle(t, e.p.Dir) // as stored before the upgrade

	// Calls keep being recorded, so the conversion has work and waits.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 1; ; i++ {
			save(fmt.Sprintf("more-%d", i), 0)
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	converted := make(chan error, 1)
	go func() {
		_, err := e.s.ConvertBodies(t.Context())
		converted <- err
	}()
	deadline := time.Now().Add(30 * time.Second)
	for e.s.ConvertProgress().Waiting != "recording" {
		if time.Now().After(deadline) {
			t.Fatal("the conversion never waited")
		}
		time.Sleep(time.Millisecond)
	}
	c := read()
	if c == nil || c.State != "waiting" || c.Waiting != "recording" || c.Done == nil || *c.Done != 0 || c.Total == nil || *c.Total != 1 {
		t.Errorf("progress while it waits: %+v", c)
	}
	close(stop)
	<-stopped
	if err := <-converted; err != nil {
		t.Fatal(err)
	}
	if c := read(); c != nil {
		t.Errorf("progress after the end: %+v", c)
	}
}
