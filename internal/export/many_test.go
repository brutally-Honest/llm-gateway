package export

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// spec 060 AC21, AC11: a session id in the several-session Markdown is a code span, so a
// hostile one cannot start a heading, a link or a fence; the file name is safe.
func TestRenderMany_HostileIDAndSafeName(t *testing.T) {
	id := "```\n# heading\n[x](javascript:alert(1))"
	items := []Item{{ID: id, View: timeline.View{Overview: timeline.Overview{Title: "one"}}, Incomplete: true}, {ID: "b"}}
	md := string(RenderMany(items, FormatMarkdown))
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(l, "# heading") || strings.HasPrefix(l, "```") || strings.HasPrefix(l, "[x]") {
			t.Errorf("captured id shaped a line: %q", l)
		}
	}
	if strings.Count(md, IncompleteNote) != 2 {
		t.Errorf("want the note once for the file and once for the incomplete session:\n%s", md)
	}
	var doc struct {
		Format     string `json:"format"`
		Incomplete bool   `json:"incomplete"`
		Sessions   []struct {
			SessionID  string   `json:"session_id"`
			Incomplete bool     `json:"incomplete"`
			Diffs      *DiffSet `json:"diffs"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(RenderMany(items, FormatJSON), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != JSONManyFormat || !doc.Incomplete || doc.Sessions[0].SessionID != id || !doc.Sessions[0].Incomplete ||
		doc.Sessions[1].Incomplete || doc.Sessions[0].Diffs != nil {
		t.Errorf("doc = %+v", doc)
	}
	for _, f := range []string{FormatMarkdown, FormatJSON} {
		n := ManyFileName([]string{id, "../x"}, f)
		if !strings.HasPrefix(n, "sessions-2-") || strings.ContainsAny(n, "/\\\"\n ") || len(n) > 100 {
			t.Errorf("name %q", n)
		}
	}
	if ManyFileName([]string{"a", "b"}, "") == ManyFileName([]string{"b", "a"}, "") {
		t.Error("the order of the ids is part of the name")
	}
}
