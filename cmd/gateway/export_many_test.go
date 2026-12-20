package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// addSession stores one more claude-code session, of one exchange, in the store at dir.
func addSession(t *testing.T, dir, key string) string {
	t.Helper()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ex := &core.Exchange{RequestID: "x-" + key, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "claude-code",
		Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: key,
		Start: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	ex.End = ex.Start.Add(time.Second)
	if err := s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	return sessionURLID("local", "claude-code", key)
}

// spec 060 AC23: several ids give one several-session file, in the order given; a repeat
// counts once, so one id twice is the single-session export; 21 ids are a usage error and
// an unknown one is named.
func TestExport_SeveralSessions(t *testing.T) {
	dir := exportStore(t)
	a := sessionURLID("local", "claude-code", exportSession)
	b := addSession(t, dir, "second")

	code, out, errOut := exportRun(t, dir, "-format", "json", b, a, "-diffs", b)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var doc struct {
		Format   string `json:"format"`
		Sessions []struct {
			SessionID string          `json:"session_id"`
			Diffs     *export.DiffSet `json:"diffs"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%.300s", err, out)
	}
	if doc.Format != export.JSONManyFormat || len(doc.Sessions) != 2 || doc.Sessions[0].SessionID != b ||
		doc.Sessions[1].SessionID != a || doc.Sessions[0].Diffs == nil {
		t.Errorf("doc = %+v", doc)
	}

	_, twice, _ := exportRun(t, dir, a, a)
	_, once, _ := exportRun(t, dir, a)
	if twice != once {
		t.Error("one id twice must be the single-session export")
	}

	many := []string{}
	for i := range 21 {
		many = append(many, sessionURLID("local", "claude-code", fmt.Sprint("k", i)))
	}
	if code, _, _ := exportRun(t, dir, many...); code != exitConfig {
		t.Errorf("21 ids: exit %d, want %d", code, exitConfig)
	}
	nope := sessionURLID("local", "claude-code", "nope")
	code, _, errOut = exportRun(t, dir, a, nope)
	if code != exitRuntime || !strings.Contains(errOut, nope) {
		t.Errorf("unknown second id: exit %d, %s", code, errOut)
	}
}
