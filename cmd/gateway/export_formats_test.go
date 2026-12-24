package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

func TestExport_DefaultOutputUnchanged(t *testing.T) {
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)
	// The first run loads the config, which installs the price table the view reads, so
	// the reference is built after it.
	_, first, _ := exportRun(t, dir, id)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	view, incomplete, err := ui.SessionView(t.Context(), r, ui.ViewSettings{Rules: uiRules()}, id)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	want := export.MarkdownWith(view, incomplete)
	for _, args := range [][]string{{id}, {"-format", "markdown", id}} {
		code, out, _ := exportRun(t, dir, args...)
		if code != exitOK || out != want || out != first {
			t.Errorf("%v: exit %d; output differs from export.MarkdownWith (%d vs %d bytes)", args, code, len(out), len(want))
		}
	}
}

func TestExport_JSONAndDiffsFlags(t *testing.T) {
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)
	for _, args := range [][]string{{"-format", "json", "-diffs", id}, {id, "-format=json", "-diffs"}} {
		code, out, errOut := exportRun(t, dir, args...)
		if code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, errOut)
		}
		var d struct {
			Format  string `json:"format"`
			Version int    `json:"version"`
			Diffs   *struct {
				Items []struct {
					Path, Status string
				} `json:"items"`
			} `json:"diffs"`
		}
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("%v: %v\n%.300s", args, err, out)
		}
		if d.Format != "llm-gateway.session-export" || d.Version != 1 || d.Diffs == nil || len(d.Diffs.Items) != 1 ||
			d.Diffs.Items[0].Status != export.StatusNoCopy { // the seeded change stored no copy
			t.Errorf("%v: doc = %+v", args, d)
		}
	}
	_, md, _ := exportRun(t, dir, "-diffs", id)
	if !strings.Contains(md, "## File diffs") || !strings.Contains(md, "no copy is stored") {
		t.Errorf("-diffs Markdown lacks the section:\n%s", md)
	}
	_, plain, _ := exportRun(t, dir, id)
	if strings.Contains(plain, "File diffs") || !strings.HasPrefix(md, plain) {
		t.Error("-diffs must only append to the default output")
	}
}

// A change whose stored copies cannot be read still gets its entry, says so, and the
// export is marked incomplete; the exit code stays 0.
func TestExport_DiffsUnreadableCopy(t *testing.T) {
	dir := fixtureStore(t)
	seedEffects(t, dir, true)
	code, out, errOut := exportRun(t, dir, "-diffs", sessionURLID("local", "claude-code", exportSession))
	if code != exitOK || !strings.Contains(out, "/work/lost.go") || !strings.Contains(out, "could not be read") ||
		!strings.Contains(out, export.IncompleteNote) || !strings.Contains(errOut, "export incomplete") {
		t.Errorf("exit %d\nstderr: %s\nstdout tail: %.1500s", code, errOut, out[max(0, len(out)-1500):])
	}
}

func TestExport_BadFormatIsAConfigError(t *testing.T) {
	dir := exportStore(t)
	code, out, errOut := exportRun(t, dir, "-format", "pdf", sessionURLID("local", "claude-code", exportSession))
	if code != exitConfig || out != "" || !strings.Contains(errOut, "pdf") || !strings.Contains(errOut, "-format") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
