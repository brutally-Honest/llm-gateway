package main

import (
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 070: in every made-up session's Markdown export the table's total row has the session's
// calls, and a session with sub-agents names each of them.
func TestExport_MarkdownWhoDidWhatOfFixtures(t *testing.T) {
	with := 0
	for _, f := range sessionfixtures.All() {
		v := fixtureView(t, f.Fill)
		md := export.Markdown(v)
		if len(v.Agents) == 0 {
			if strings.Contains(md, "Who did what") {
				t.Errorf("%s: a table with no sub-agent", f.Name)
			}
			continue
		}
		with++
		total := ""
		for _, l := range strings.Split(md, "\n") {
			if strings.HasPrefix(l, "| **Total** |") {
				total = l
			}
		}
		if cells := strings.Split(total, "|"); len(cells) < 6 || strings.TrimSpace(cells[5]) != fmt.Sprint(v.Overview.Calls) {
			t.Errorf("%s: total row %q, want %d calls", f.Name, total, v.Overview.Calls)
		}
		for _, a := range v.Agents {
			if !strings.Contains(md, "### `"+a.Name+"`") {
				t.Errorf("%s: no part for %q", f.Name, a.Name)
			}
		}
	}
	if with < 6 {
		t.Errorf("only %d sessions with sub-agents", with)
	}
}

// 070: the exported file is what a command writes, with the table in it.
func TestExport_MarkdownOfASubagentSession(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	id := sessionfixtures.FourRows(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := exportRun(t, dir, id)
	if code != exitOK || !strings.Contains(out, "## Who did what") || !strings.Contains(out, "You ran (`!`):") {
		t.Errorf("exit %d, %s\n%.800s", code, errOut, out)
	}
}
