package ui

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func webFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := fs.ReadFile(webFS, p)
		out[strings.TrimPrefix(p, "web/")] = string(b)
		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var refRE = regexp.MustCompile(`(?i)<(?:script|link)\b[^>]*?\b(?:src|href)="([^"]+)"`)

func TestWeb_ReferencedAssetsAreEmbedded(t *testing.T) {
	files := webFiles(t)
	refs := refRE.FindAllStringSubmatch(files["index.html"], -1)
	if len(refs) == 0 {
		t.Fatal("index.html references no script or stylesheet")
	}
	for _, m := range refs {
		if _, ok := files[m[1]]; !ok {
			t.Errorf("index.html references %q, not embedded", m[1])
		}
	}
	importRE := regexp.MustCompile(`(?:from|import)\s*\(?\s*"\./([^"]+)"`)
	for name, src := range files {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		for _, m := range importRE.FindAllStringSubmatch(src, -1) {
			if _, ok := files[m[1]]; !ok {
				t.Errorf("%s imports %q, not embedded", name, m[1])
			}
		}
	}
}

// inlineOrExternalBad names what no embedded web file may hold.
var inlineOrExternalBad = map[string]*regexp.Regexp{
	"absolute url":    regexp.MustCompile(`(?i)(?:https?:)?//[a-z0-9.-]+\.[a-z]{2,}|\bhttps?://`),
	"inline script":   regexp.MustCompile(`(?i)<script\b(?:[^>]*\bsrc=)?[^>]*>\s*[^<\s]`),
	"style element":   regexp.MustCompile(`(?i)<style\b`),
	"style attribute": regexp.MustCompile(`(?i)\sstyle\s*=`),
	"event handler":   regexp.MustCompile(`(?i)\son[a-z]+\s*=\s*["']`),
	"css import/url":  regexp.MustCompile(`(?i)@import|url\(\s*["']?(?:https?:)?//`),
}

// jsLineComment matches a // comment. The // must not follow a colon or an opening quote,
// so the URL inside a string is left for the guard to see.
var jsLineComment = regexp.MustCompile("(?m)(^|[^:\"'`])//.*$")

// svgNamespaceLiteral is the guard's one exemption, matched whole with its quotes: the
// SVG namespace, an identifier createElementNS needs and the browser never fetches.
const svgNamespaceLiteral = `"http://www.w3.org/2000/svg"`

// svgNamespaceAttr is the same namespace as a standalone .svg file must declare it on its
// root (spec 027 C7a, the logo mark): an identifier, never fetched.
const svgNamespaceAttr = `xmlns="http://www.w3.org/2000/svg"`

// inlineOrExternalFindings lists what a web file breaks. Line comments of a script are
// ignored; the SVG namespace is exempt as a script's string literal and as an .svg file's
// xmlns attribute, nowhere else.
func inlineOrExternalFindings(name, src string) []string {
	if strings.HasSuffix(name, ".js") {
		src = jsLineComment.ReplaceAllString(src, "$1")
		src = strings.ReplaceAll(src, svgNamespaceLiteral, `""`)
	}
	if strings.HasSuffix(name, ".svg") {
		src = strings.ReplaceAll(src, svgNamespaceAttr, `xmlns=""`)
	}
	var out []string
	for what, re := range inlineOrExternalBad {
		if re.MatchString(src) {
			out = append(out, what)
		}
	}
	return out
}

func TestWeb_NoInlineOrExternalReferences(t *testing.T) {
	for name, src := range webFiles(t) {
		for _, what := range inlineOrExternalFindings(name, src) {
			t.Errorf("%s: %s", name, what)
		}
	}
}

// The guard sees URLs inside script strings, ignores them in comments, and exempts the
// SVG namespace literal exactly: nothing near it, and nowhere but a script.
func TestWeb_GuardExemptsOnlyTheSVGNamespace(t *testing.T) {
	allowed := map[string]string{
		"exact literal":    `const SVG_NS = "http://www.w3.org/2000/svg";`,
		"comment":          `const a = 1; // see https://example.com/doc`,
		"whole comment":    `// see http://example.com/doc`,
		"comment after ns": `const SVG_NS = "http://www.w3.org/2000/svg"; // https://example.com`,
	}
	for what, src := range allowed {
		if got := inlineOrExternalFindings("a.js", src); len(got) != 0 {
			t.Errorf("%s: flagged %v: %s", what, got, src)
		}
	}
	banned := map[string]string{
		"other url":         `const u = "https://evil.example.com/x.js";`,
		"http url":          `fetch("http://evil.example.com");`,
		"protocol relative": `const u = "//evil.example.com/x.js";`,
		"https namespace":   `const u = "https://www.w3.org/2000/svg";`,
		"longer path":       `const u = "http://www.w3.org/2000/svg/x.js";`,
		"prefix of path":    `const u = "http://www.w3.org/2000/sv";`,
		"other w3 path":     `const u = "http://www.w3.org/1999/xlink";`,
		"unquoted":          `fetch(http://www.w3.org/2000/svg);`,
		"after the literal": `const a = "http://www.w3.org/2000/svg", b = "https://evil.example.com";`,
		"template literal":  "const u = `http://www.w3.org/2000/svg`;",
	}
	for what, src := range banned {
		if got := inlineOrExternalFindings("a.js", src); !slices.Contains(got, "absolute url") {
			t.Errorf("%s: not flagged: %s", what, src)
		}
	}
	if got := inlineOrExternalFindings("index.html", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`); !slices.Contains(got, "absolute url") {
		t.Error("the exemption reached a file that is not a script")
	}
	// an .svg file may declare the namespace on its root, exactly, and nothing more
	if got := inlineOrExternalFindings("logo.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0"/></svg>`); len(got) != 0 {
		t.Errorf("an svg's own namespace flagged %v", got)
	}
	svgBanned := map[string]string{
		"xlink namespace": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"></svg>`,
		"linked image":    `<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.example.com/x.png"/></svg>`,
		"https namespace": `<svg xmlns="https://www.w3.org/2000/svg"></svg>`,
		"single quotes":   `<svg xmlns='http://www.w3.org/2000/svg'></svg>`,
		"css url inside":  `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(//evil.example.com/a.css)</style></svg>`,
	}
	for what, src := range svgBanned {
		if got := inlineOrExternalFindings("logo.svg", src); len(got) == 0 {
			t.Errorf("svg %s: not flagged: %s", what, src)
		}
	}
}

// The browser takes side calls and reminders from the API and never reads message text to
// decide (AC40). These strings are what the client rules match on, so no file of the web
// client may hold them, in any case. Test inputs may: a fixture needs real text to show
// the browser leaves it alone.
func TestWeb_NoSideCallTextMatching(t *testing.T) {
	files := webFiles(t)
	if _, ok := files["app.js"]; !ok {
		t.Fatal("the web files were not read")
	}
	for name, src := range files {
		for _, bad := range []string{"quota", "<system-reminder>", "<session>", "write the title"} {
			if strings.Contains(strings.ToLower(src), bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
}

func TestWeb_NoHTMLInjectionSinks(t *testing.T) {
	sinks := []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "createContextualFragment", "srcdoc"}
	for name, src := range webFiles(t) {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		for _, s := range sinks {
			if strings.Contains(src, s) {
				t.Errorf("%s uses %s", name, s)
			}
		}
	}
}

// TestWeb_ServesHarnessBadgeRendering: the tool line shows its state and agent label, the
// story renders the tools only hooks saw and says when no model call was captured, and
// the sessions list shows the hooks-only label. All text goes through textContent (no HTML
// sinks, tested above). The details dialog shows the hook input when it differs, with its
// own omitted-bytes note.
func TestWeb_ServesHarnessBadgeRendering(t *testing.T) {
	files := webFiles(t)
	want := map[string][]string{
		"story.js":         {"markText(l.state, ok)", "l.agent", "t.hook_tools", "The hooks saw:"},
		"dialog.js":        {"det.input_differs", "det.hook_input", "det.hook_omitted_bytes", "det.hooks"},
		"sessions-page.js": {"hooks_only", "hooks only"},
	}
	for name, subs := range want {
		for _, sub := range subs {
			if !strings.Contains(files[name], sub) {
				t.Errorf("%s does not contain %q", name, sub)
			}
		}
	}
}

// TestWeb_ComponentsCallTheTestedHelpers: the omitted-bytes note and the hook input's
// truncation live in entries.js, where the Node tests run them; the components
// must call those functions, not repeat the logic. A live view event reaches the session
// page through mergeView, which the Node tests run, and the page swaps turns by key (spec
// 016 AC12).
func TestWeb_ComponentsCallTheTestedHelpers(t *testing.T) {
	files := webFiles(t)
	want := map[string][]string{
		"api.js":          {"export const STREAM_EVENTS", "for (const name of STREAM_EVENTS)"},
		"app.js":          {"page.applyEvent(data)", "stream?view=1"},
		"session-page.js": {"export function mergeView", "page.applyEvent = (ev) => page.setView(mergeView(view, ev))", "k.hash !== t.hash"},
		"entries.js":      {"export function omittedNote", "export function hookInputEntry"},
	}
	for name, subs := range want {
		for _, sub := range subs {
			if !strings.Contains(files[name], sub) {
				t.Errorf("%s does not contain %q", name, sub)
			}
		}
	}
}

// TestWeb_NoContextPercentAndMoneyOnlyFromCost: no view shows a share of a context window
// (013 AC35). The one percentage on a page is a part's share of the time in turns, on the hover of
// the time chart (074), so time-chart.js alone may write one and says nothing of a context. Money, which 013 AC35 kept off every view, is shown since spec 020 only as the
// API-equivalent cost: cost.js is the one file that writes an amount, and it labels every
// amount as what the tokens would cost, not what was charged (020 AC8, research D12).
func TestWeb_NoContextPercentAndMoneyOnlyFromCost(t *testing.T) {
	percent := regexp.MustCompile(`(?i)percent|\d%|\}\s*%|"%|%"`)
	// 013's money patterns (a currency sign before a digit, "${…} usd"), plus a pound or euro
	// sign anywhere, "$${", a string that starts with "$" and a digit, "< $", or an amount
	// field of the API ("\x60" is a backtick)
	money := regexp.MustCompile("(?i)[$€£]\\s*\\d|\\$\\{[^}]*\\}\\s*usd|[€£]|\\$\\$\\{|[\"'\x60]\\$\\s*\\d|< \\$|\\.usd\\b|usd_per_mtok")
	comment := regexp.MustCompile(`(?m)//.*$`)
	files := webFiles(t)
	for name, src := range files {
		if !strings.HasSuffix(name, ".js") && name != "index.html" {
			continue
		}
		src = comment.ReplaceAllString(src, "")
		if m := percent.FindString(src); m != "" && name != "time-chart.js" {
			t.Errorf("%s shows a percentage: %q", name, m)
		}
		if m := money.FindString(src); m != "" && name != "cost.js" {
			t.Errorf("%s writes money itself (only cost.js may): %q", name, m)
		}
	}
	if m := regexp.MustCompile("(?i)context|token").FindString(comment.ReplaceAllString(files["time-chart.js"], "")); m != "" {
		t.Errorf("time-chart.js, the one file with a percentage, speaks of %q", m)
	}
	c := files["cost.js"]
	for _, want := range []string{"API-equivalent", "not what was charged"} {
		if !strings.Contains(c, want) {
			t.Errorf("cost.js does not label amounts with %q", want)
		}
	}
	for name, src := range files {
		if strings.HasSuffix(name, ".js") && strings.Contains(src, ".cost") && name != "cost.js" && !strings.Contains(src, `from "./cost.js"`) {
			t.Errorf("%s reads a cost without cost.js", name)
		}
	}
}

// TestWeb_ActionsAreButtonsOrLinks: a click handler sits only on a real <button> or <a>,
// never on a generic element dressed up with a role or an inline handler (AC33).
func TestWeb_ActionsAreButtonsOrLinks(t *testing.T) {
	files := webFiles(t)
	click := regexp.MustCompile(`(\w+)\.addEventListener\("click"`)
	for name, src := range files {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		if strings.Contains(src, `"role", "button"`) || strings.Contains(src, "onclick") {
			t.Errorf("%s fakes a button", name)
		}
		for _, m := range click.FindAllStringSubmatch(src, -1) {
			decl := regexp.MustCompile(`(?:const|let)\s+` + m[1] + `\s*=\s*(?:document\.createElement\("(?:button|a)"\)|el\("(?:button|a)")`)
			if !decl.MatchString(src) {
				t.Errorf("%s: click handler on %s, which is not a button or link", name, m[1])
			}
		}
	}
	// fmt.js builds the buttons of every page
	for _, name := range []string{"shell.js", "tool-card.js", "fmt.js"} {
		if !strings.Contains(files[name], `addEventListener("click"`) {
			t.Errorf("%s: expected a click handler on a button", name)
		}
	}
}
