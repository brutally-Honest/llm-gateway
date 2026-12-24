package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

var orgLabelShape = regexp.MustCompile(`^org [0-9a-f]{6}$`)

// testOrgID is a UUID-shaped id made at run time, so the repo holds none.
func testOrgID() string {
	sum := sha256.Sum256([]byte("accounts test organisation"))
	id := make([]byte, 0, 36)
	for i, b := range sum[:16] {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			id = append(id, '-')
		}
		id = append(id, "0123456789abcdef"[b>>4], "0123456789abcdef"[b&15])
	}
	return string(id)
}

// AC4: the organisation label comes from the adapter of the call's protocol; a protocol
// with none has no label.
func TestOrgLabelByProtocol(t *testing.T) {
	h := http.Header{}
	h.Set("Anthropic-Organization-Id", testOrgID())
	if got := orgLabel("anthropic", h); !orgLabelShape.MatchString(got) {
		t.Errorf("anthropic = %q", got)
	}
	for _, protocol := range []string{"openai-chat", "nope", ""} {
		if got := orgLabel(protocol, h); got != "" {
			t.Errorf("%q = %q, want none", protocol, got)
		}
	}
}

// AC2, AC4: the views of the page and of an export are built with the config's names and
// the organisation labels.
func TestViewSettings_Accounts(t *testing.T) {
	names := map[string]string{"~/.claude": "work"}
	vs := viewSettings(config.Config{Accounts: names})
	if !maps.Equal(vs.Accounts, names) || vs.OrgLabel == nil {
		t.Errorf("Accounts = %v, OrgLabel set %v", vs.Accounts, vs.OrgLabel != nil)
	}
}

// AC1, AC2, AC4, AC7: `gateway export` shows the account in Markdown and in JSON.
func TestExport_ShowsTheAccount(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	dir := fixtureStore(t)
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	err = s.SaveHook(t.Context(), &store.HookRecord{
		PrincipalID: core.PrincipalLocal, Client: "claude-code", Seq: 1, ReceivedAt: time.Now(),
		Payload: []byte(`{"transcript_path":"/home/u/.claude-personal/projects/p/s.jsonl"}`),
		Event:   core.HarnessEvent{Phase: core.PhasePrompt, SessionKey: exportSession, SourceName: "prompt"},
	})
	if cerr := s.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	orgID := testOrgID()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	headers, err := json.Marshal(http.Header{"Anthropic-Organization-Id": {orgID}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE exchanges SET response_headers = ?`, string(headers))
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("ui:\n  accounts:\n    ~/.claude-personal: personal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := sessionURLID("local", "claude-code", exportSession)

	code, out, errOut := exportRun(t, dir, "-config", cfg, "-format", "json", id)
	if code != exitOK {
		t.Fatalf("json export = %d %s", code, errOut)
	}
	var doc struct {
		Session struct {
			Overview struct {
				Account struct {
					Label, Name, Folder string
					Orgs                []string
				} `json:"account"`
			} `json:"overview"`
		} `json:"session"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	a := doc.Session.Overview.Account
	if a.Label != "personal" || a.Name != "personal" || a.Folder != "~/.claude-personal" ||
		len(a.Orgs) != 1 || !orgLabelShape.MatchString(a.Orgs[0]) {
		t.Fatalf("account = %+v", a)
	}
	if strings.Contains(out, orgID) {
		t.Error("the JSON export holds the organisation's id")
	}

	code, md, errOut := exportRun(t, dir, "-config", cfg, id)
	if code != exitOK {
		t.Fatalf("markdown export = %d %s", code, errOut)
	}
	if want := "- Account: `personal`, `~/.claude-personal`, `" + a.Orgs[0] + "`\n"; !strings.Contains(md, want) {
		t.Errorf("markdown has no %q", want)
	}
	if strings.Contains(md, orgID) {
		t.Error("the Markdown export holds the organisation's id")
	}
}
