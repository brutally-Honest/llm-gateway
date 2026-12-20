package export_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/export"
)

func TestRender_MarkdownWithoutDiffsIsByteIdentical(t *testing.T) {
	for _, inc := range []bool{false, true} {
		got := string(export.Render(sample(), "id1", inc, nil, export.FormatMarkdown))
		if want := export.MarkdownWith(sample(), inc); got != want {
			t.Errorf("incomplete=%v: Render differs from MarkdownWith", inc)
		}
		if got2 := string(export.Render(sample(), "id1", inc, nil, "")); got2 != got {
			t.Errorf("empty format is not Markdown")
		}
	}
}

func allStatuses() *export.DiffSet {
	return &export.DiffSet{LimitBytes: 4 << 20, LimitHit: true, Items: []export.DiffEntry{
		{EffectID: 1, Path: "/w/a.go", Change: "modified", At: "t1", Status: export.StatusOK, Diff: "@@ -1 +1 @@\n-a\n+b\n"},
		{EffectID: 2, Path: "/w/b.go", Change: "modified", At: "t2", Status: export.StatusOK, Diff: "@@ -1 +1 @@\n-a\n+b\n", Truncated: true},
		{EffectID: 3, Path: "/w/c", Change: "modified", Status: export.StatusNoBefore, Note: "no earlier version"},
		{EffectID: 4, Path: "/w/d", Change: "created", Status: export.StatusNoCopy, Note: "no copy"},
		{EffectID: 5, Path: "/w/e", Change: "created", Status: export.StatusUnreadable, Note: "unreadable"},
		{EffectID: 6, Path: "/w/f", Change: "created", Status: export.StatusBinary, Note: "binary"},
		{EffectID: 7, Path: "/w/g", Change: "created", Status: export.StatusTooBig, Note: "too big"},
		{EffectID: 8, Path: "/w/h", Change: "created", Status: export.StatusLimit, Note: "over the limit"},
	}}
}

func TestRender_MarkdownDiffSectionCoversEveryStatus(t *testing.T) {
	out := string(export.Render(sample(), "id1", false, allStatuses(), export.FormatMarkdown))
	base := export.MarkdownWith(sample(), false)
	if !strings.HasPrefix(out, base+"## File diffs\n\n") {
		t.Fatalf("diffs are not appended after Sites:\n%s", out)
	}
	for _, want := range []string{"```diff\n@@ -1 +1 @@\n-a\n+b\n```", "(diff truncated at the line limit)",
		"no earlier version", "no copy", "unreadable", "binary", "too big", "over the limit",
		"diff limit of 4 MiB was hit: 1 file changes"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "\n### "); n != 8 {
		t.Errorf("%d entry headings, want 8", n)
	}
}

func TestRender_MarkdownNoFileChanges(t *testing.T) {
	out := string(export.Render(sample(), "id", false, &export.DiffSet{LimitBytes: 4 << 20}, export.FormatMarkdown))
	if !strings.HasSuffix(out, "## File diffs\n\nNo file changes.\n") {
		t.Errorf("tail = %q", out[len(out)-60:])
	}
}

// Captured text in a path, a note or a diff cannot open a heading, end a fence or add a link.
func TestRender_HostileTextStaysInsideItsStructure(t *testing.T) {
	hostile := "x`\n```\n````\r\n# H1\r- [x](javascript:alert(1)) </script>"
	set := &export.DiffSet{LimitBytes: 1 << 20, Items: []export.DiffEntry{
		{EffectID: 1, Path: "/w/" + hostile, Change: hostile, At: hostile, Status: export.StatusOK,
			Diff: "@@ -1 +1 @@\n-" + hostile + "\n+``````\n+# not a heading\r+```\n", Truncated: true},
		{EffectID: 2, Path: hostile, Change: "created", Status: export.StatusBinary, Note: hostile},
	}}
	out := string(export.Render(sample(), "id", false, set, export.FormatMarkdown))
	section := out[strings.Index(out, "## File diffs"):]
	if strings.Contains(section, "\r") {
		t.Error("a CR survived")
	}
	var fence string
	for _, l := range strings.Split(section, "\n") {
		if fence != "" {
			if strings.HasPrefix(l, fence) && strings.Trim(l, "`") == "" {
				fence = ""
			}
			continue
		}
		if m := regexp.MustCompile("^(`{3,})diff$").FindStringSubmatch(l); m != nil {
			fence = m[1]
			continue
		}
		// outside fences only our own headings may start with # or a fence
		if strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "## File diffs") && !strings.HasPrefix(l, "### ") {
			t.Errorf("captured text became a heading: %q", l)
		}
		if strings.HasPrefix(l, "### ") && !strings.Contains(l, "`") {
			t.Errorf("entry heading without a code span: %q", l)
		}
		if strings.HasPrefix(l, "```") || strings.Contains(l, "<") && !strings.Contains(l, "\\<") && !strings.Contains(l, "`") {
			t.Errorf("unescaped structure outside a fence: %q", l)
		}
		if strings.Contains(l, "](") && !strings.Contains(l, "\\]") && !strings.Contains(l, "`") {
			t.Errorf("link syntax outside code: %q", l)
		}
	}
	if fence != "" {
		t.Errorf("fence %q never closed", fence)
	}
	if !strings.Contains(section, "``````` diff") && !strings.Contains(section, "```````diff") {
		t.Errorf("fence is not longer than the 6-backtick run in the diff:\n%s", section)
	}
}

func TestRender_JSONRoundTrip(t *testing.T) {
	type doc struct {
		Format     string          `json:"format"`
		Version    int             `json:"version"`
		Warning    string          `json:"warning"`
		Incomplete bool            `json:"incomplete"`
		SessionID  string          `json:"session_id"`
		Session    json.RawMessage `json:"session"`
		Diffs      *export.DiffSet `json:"diffs"`
	}
	decode := func(b []byte) doc {
		t.Helper()
		if len(b) == 0 || b[len(b)-1] != '\n' || !strings.Contains(string(b), "\n  \"format\"") {
			t.Fatalf("not indented with a trailing newline: %q", b)
		}
		var d doc
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := decode(export.Render(sample(), "sid", true, nil, export.FormatJSON))
	if d.Format != "llm-gateway.session-export" || d.Version != 1 || !d.Incomplete || d.SessionID != "sid" || d.Diffs != nil {
		t.Errorf("doc = %+v", d)
	}
	if !strings.Contains(d.Warning, "secrets") || strings.ContainsAny(d.Warning, "*>`") {
		t.Errorf("warning = %q", d.Warning)
	}
	if !strings.Contains(string(d.Session), `"Fix the parser"`) {
		t.Errorf("session lacks the view")
	}
	d = decode(export.Render(sample(), "sid", false, allStatuses(), export.FormatJSON))
	if d.Incomplete || d.Diffs == nil || len(d.Diffs.Items) != 8 || !d.Diffs.LimitHit || d.Diffs.LimitBytes != 4<<20 {
		t.Errorf("diffs = %+v", d.Diffs)
	}
	if d.Diffs.Items[1].Truncated != true || d.Diffs.Items[7].Status != export.StatusLimit {
		t.Errorf("items = %+v", d.Diffs.Items)
	}
	empty := decode(export.Render(sample(), "sid", false, &export.DiffSet{}, export.FormatJSON))
	if empty.Diffs == nil || empty.Diffs.Items == nil {
		t.Errorf("an empty set must serialise items as [] : %+v", empty.Diffs)
	}
	a := export.Render(sample(), "sid", false, allStatuses(), export.FormatJSON)
	if string(a) != string(export.Render(sample(), "sid", false, allStatuses(), export.FormatJSON)) {
		t.Error("JSON is not deterministic")
	}
}

func TestParseFormatAndContentType(t *testing.T) {
	for in, want := range map[string]string{"": "markdown", "markdown": "markdown", "json": "json"} {
		if got, err := export.ParseFormat(in); err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"pdf", "JSON", "md", " json"} {
		if _, err := export.ParseFormat(bad); err == nil {
			t.Errorf("ParseFormat(%q) accepted", bad)
		}
	}
	if export.ContentType("json") != "application/json; charset=utf-8" || export.ContentType("markdown") != "text/markdown; charset=utf-8" {
		t.Error("content types")
	}
}

func TestFileName_IsSafe(t *testing.T) {
	ok := regexp.MustCompile(`^session-[A-Za-z0-9_-]+\.(md|json)$`)
	long := strings.Repeat("k", 500)
	for _, c := range [][2]string{
		{"claude-code", "abc-123"}, {"cc", "../../etc/passwd"}, {"cc", `"; x=`}, {"cc", "a\nb\r\nc"},
		{"cc", "日本語-ключ"}, {"cc", ".hidden"}, {"cc", long}, {long, long}, {"", ""}, {"..", "/"},
	} {
		for _, f := range []string{"markdown", "json"} {
			n := export.FileName(c[0], c[1], c[0]+"|"+c[1], f)
			if !ok.MatchString(n) || len(n) > 100 || strings.Contains(n, "--") {
				t.Errorf("FileName(%q,%q) = %q", c[0], c[1], n)
			}
		}
	}
	if n := export.FileName("cc", "abc", "id", "markdown"); !strings.HasPrefix(n, "session-cc-abc-") || !strings.HasSuffix(n, ".md") {
		t.Errorf("name = %q", n)
	}
	if export.FileName("cc", "../a", "id1", "json") == export.FileName("cc", "../a", "id2", "json") {
		t.Error("different ids share a name")
	}
}
