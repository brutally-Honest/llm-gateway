package install

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// boxChars are the thin box's characters; unstyled output has none of them.
const boxChars = "┌┐└┘│"

func noStyle(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "\x1b") {
		t.Errorf("escape code in unstyled output:\n%q", out)
	}
	if strings.ContainsAny(out, boxChars) {
		t.Errorf("box character in unstyled output:\n%s", out)
	}
	if strings.Contains(out, "─") {
		t.Errorf("box rule in unstyled output:\n%s", out)
	}
}

// AC31: with Style off, install, doctor and uninstall print no escape code and no box.
func TestUnstyledOutputHasNoEscapeOrBox(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	noStyle(t, f.out.String())
	f.install(InstallOptions{Yes: true, DryRun: true})
	noStyle(t, f.out.String())
	f.healthy = false
	f.env.HealthWait = 0
	f.install(InstallOptions{Yes: true}) // the unhealthy path
	noStyle(t, f.out.String())
	f.healthy = true
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{})
	noStyle(t, f.out.String())
	f.uninstall(UninstallOptions{Yes: true})
	noStyle(t, f.out.String())
}

func styledFake(t *testing.T) *fake {
	t.Helper()
	f := newFake(t, "linux")
	f.env.Style = true
	f.svc.running = false
	f.env.Service = systemdLike{f.svc}
	return f
}

// AC34, AC31: styled output has the boxed banner, bold headings, coloured marks, dim
// explanations and the boxed Installed summary; copy lines hold no escape code.
func TestStyledInstallHasBoxAndColour(t *testing.T) {
	f := styledFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	if !strings.HasPrefix(out, "┌─") || !strings.Contains(out, "│ llm-gateway installer · 1.2.3 │\n└─") {
		t.Errorf("no boxed banner:\n%s", out)
	}
	for _, want := range []string{
		"\x1b[1mPlan\x1b[0m\n",
		"\x1b[1mChanges\x1b[0m\n",
		"\x1b[32m✓\x1b[0m",
		"\x1b[2mfrom this gateway binary\x1b[0m",
		"┌─ Installed ─",
		"│ Version  ",
		"│ Open a new terminal, then run claude.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, "log: ") && strings.Contains(line, "\x1b") {
			t.Errorf("the log: line is styled: %q", line)
		}
		if strings.Contains(line, "Gateway answers") && !strings.Contains(line, "\x1b[32m✓\x1b[0m Gateway answers on 127.0.0.1:7197") {
			t.Errorf("the answer line is not a green tick: %q", line)
		}
	}
	// The box lines are all as wide as each other, escape codes not counted.
	box := from(t, out, "┌─ Installed")
	width := -1
	for line := range strings.SplitSeq(strings.TrimSuffix(box, "\n"), "\n") {
		if width < 0 {
			width = visibleLen(line)
		}
		if visibleLen(line) != width {
			t.Errorf("box line %q is %d wide, want %d", line, visibleLen(line), width)
		}
	}
	if strings.Contains(box, "log:") {
		t.Errorf("a copy line is inside the box:\n%s", box)
	}
	// The spinner ran and was cleared before the answer line.
	if !strings.Contains(out, "\r\x1b[K") {
		t.Errorf("no spinner rewrite:\n%q", out)
	}
}

// A timed-out wait, styled, says so in red and stops the spinner first.
func TestStyledUnhealthyIsRed(t *testing.T) {
	f := styledFake(t)
	f.healthy = false
	f.env.HealthWait = 0
	f.install(InstallOptions{Yes: true})
	out := f.out.String()
	contains(t, out, "\x1b[31m!\x1b[0m Gateway did not answer on 127.0.0.1:7197")
	lacks(t, out, "┌─ Installed")
	if i := strings.LastIndex(out, "\r\x1b[K"); i < 0 || i > strings.Index(out, "Gateway did not answer") {
		t.Errorf("spinner not cleared before the message:\n%q", out)
	}
}

// Unstyled, the wait line is the plain "✓ Gateway answers on …" and no "Waiting for".
func TestGatewayAnswersLine(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	contains(t, f.out.String(), "\n✓ Gateway answers on 127.0.0.1:7197\n\nChanges\n")
	lacks(t, f.out.String(), "Waiting for")

	f.healthy = false
	f.env.HealthWait = 0
	f.install(InstallOptions{Yes: true})
	contains(t, f.out.String(), "\n! Gateway did not answer on 127.0.0.1:7197\n")
	contains(t, f.out.String(), "Installed, but the gateway did not answer /healthz. See its log:")
	lacks(t, f.out.String(), "Done: llm-gateway")
}

// The Installed section holds the version, the UI and the new-terminal line; the old
// Summary section and the Done line are gone; the sections end in this order.
func TestInstalledSectionAndOrder(t *testing.T) {
	f := newFake(t, "linux")
	f.path["docker"] = false // an Off line
	c := testClient()
	c.NetworkNote = "A note about networks."
	f.out.Reset()
	Install(f.env, c, InstallOptions{Yes: true})
	out := f.out.String()
	lacks(t, out, "Summary")
	lacks(t, out, "Done: llm-gateway")
	end := from(t, out, "\nChanges\n")
	last := -1
	for _, h := range []string{"\nChanges\n", "\nNotes\n", "\nOff\n", "\nInstalled\n"} {
		i := strings.Index(end, h)
		if i < 0 || i < last {
			t.Fatalf("heading %q missing or out of order:\n%s", h, end)
		}
		last = i
	}
	contains(t, out, "\nInstalled\n    Version           1.2.3\n    UI                http://127.0.0.1:7199\n    Open a new terminal, then run claude.\n")
}

// A styled long row still wraps at 80 visible columns: escape codes are not counted, and a
// styled line of exactly 80 visible columns is not noted as over-width.
func TestStyledWidthIgnoresEscapes(t *testing.T) {
	var buf bytes.Buffer
	e := &Env{Out: &buf, Style: true}
	text := strings.Repeat("word ", 40)
	e.row(markOK, "name", "state", text)
	e.more(text)
	for line := range strings.SplitSeq(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		if n := visibleLen(line); n > lineWidth {
			t.Errorf("line is %d visible columns: %q", n, line)
		}
	}
	plain := &Env{Out: &bytes.Buffer{}}
	plain.row(markOK, "name", "state", text)
	var want []string
	for _, l := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")[:len(strings.Split(plain.Out.(*bytes.Buffer).String(), "\n"))-1] {
		want = append(want, stripEscapes(l))
	}
	if strings.Join(want, "\n")+"\n" != plain.Out.(*bytes.Buffer).String() {
		t.Errorf("styled row without its escapes differs from the plain one:\n%s\n%s", strings.Join(want, "\n"), plain.Out)
	}
	if e.mark(markOff) != "\x1b[33m–\x1b[0m" || e.mark(markTodo) != "\x1b[31m!\x1b[0m" || e.mark(markFail) != "\x1b[31m✗\x1b[0m" {
		t.Errorf("marker colours: %q %q %q", e.mark(markOff), e.mark(markTodo), e.mark(markFail))
	}
	buf.Reset()
	e.raw("\x1b[32m✓\x1b[0m " + strings.Repeat("x", 78))
	if len(e.verbatim) != 0 {
		t.Errorf("a line of 80 visible columns was noted as over width: %v", maps.Keys(e.verbatim))
	}
	e.raw("\x1b[32m✓\x1b[0m " + strings.Repeat("x", 79))
	if len(e.verbatim) != 1 {
		t.Errorf("a line of 81 visible columns was not noted: %v", e.verbatim)
	}
}

// AC34 (2): one banner per run: install.sh sets LLM_GATEWAY_FROM_INSTALL_SH=1 and gateway
// install then prints none.
func TestBannerSkippedFromInstallSh(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	if !strings.HasPrefix(f.out.String(), "llm-gateway installer · 1.2.3\n\nPreflight\n") {
		t.Fatalf("banner:\n%s", f.out)
	}
	f.setEnv("LLM_GATEWAY_FROM_INSTALL_SH", "1")
	f.install(InstallOptions{Yes: true})
	if !strings.HasPrefix(f.out.String(), "Preflight\n") {
		t.Fatalf("a banner after install.sh's:\n%s", f.out)
	}
	s := styledFake(t)
	s.setEnv("LLM_GATEWAY_FROM_INSTALL_SH", "1")
	s.install(InstallOptions{Yes: true})
	lacks(t, s.out.String(), "llm-gateway installer")
}

// AC32: no terminal and no --yes, --check or --dry-run: stop after the banner, before
// preflight, exit 1, nothing written.
func TestNoTerminalStopsBeforePreflight(t *testing.T) {
	f := newFake(t, "linux")
	f.env.Interactive = false
	f.env.OpenTTY = func() (io.Reader, error) { return nil, errors.New("no /dev/tty") }
	before := f.snapshot()
	if code := f.install(InstallOptions{}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	contains(t, out, "llm-gateway installer · 1.2.3")
	containsFlat(t, out, "No terminal to answer questions on: run again with --yes to install without questions, or with --check or --dry-run to look first.")
	lacks(t, out, "Preflight")
	if !maps.Equal(before, f.snapshot()) || len(f.actions()) != 0 {
		t.Fatal("something was written or run")
	}
	for _, o := range []InstallOptions{{Check: true}, {DryRun: true}, {Yes: true}} {
		if code := f.install(o); code != ExitOK {
			t.Errorf("%+v: exit %d\n%s", o, code, f.out)
		}
		lacks(t, f.out.String(), "No terminal to answer")
	}
}

// AC32: stdin not a terminal but /dev/tty opens: the question is read from it.
func TestPromptReadsTTYWhenStdinIsNot(t *testing.T) {
	f := newFake(t, "linux")
	f.env.Interactive = false
	tty := "forever\ny\n"
	f.env.OpenTTY = func() (io.Reader, error) { return strings.NewReader(tty), nil }
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "Proceed? [Y/n] ")
	lacks(t, f.out.String(), "no terminal")
	if !f.exists(".config/llm-gateway/install-state.json") {
		t.Fatal("not installed after y on the tty")
	}

	n := newFake(t, "linux")
	n.env.Interactive = false
	n.env.OpenTTY = func() (io.Reader, error) { return strings.NewReader("n\n"), nil }
	before := n.snapshot()
	if code := n.install(InstallOptions{}); code != ExitStopped {
		t.Fatalf("n: exit %d\n%s", code, n.out)
	}
	contains(t, n.out.String(), "Stopped. Nothing was written.")
	if !maps.Equal(before, n.snapshot()) {
		t.Fatal("files written after n")
	}
}

// Later questions in a non-interactive flow keep the per-question answer.
func TestQuestionWithNoTerminalAnswersNo(t *testing.T) {
	e := &Env{Out: &bytes.Buffer{}, In: strings.NewReader("y\n")}
	if e.ask("Sure?", true) {
		t.Fatal("answered yes with no terminal")
	}
	contains(t, e.Out.(*bytes.Buffer).String(), "(no terminal: no)")
}

// AC38: the Plan's shell row says what the block does and where to see it; no diff.
func TestShellRowShowsNoDiffOutsideDryRun(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	block := f.read(".zshrc")
	n := strings.Count(block, "\n")
	plan := f.out.String()
	plan = upTo(t, plan, "Changes\n")
	flat := squash(plan)
	if !strings.Contains(flat, "shell write ~/.zshrc: adds the claude function ("+strconv.Itoa(n)+" lines) see the lines: gateway install --dry-run") {
		t.Errorf("new block row (want %d lines):\n%s", n, plan)
	}
	lacks(t, plan, "+# >>> llm-gateway >>>")
	lacks(t, plan, "+++ ")

	// A changed block.
	f.write(".zshrc", strings.Replace(block, "claude() {", "claude() { # old", 1))
	f.install(InstallOptions{Yes: true})
	plan = f.out.String()
	plan = upTo(t, plan, "Changes\n")
	if !strings.Contains(squash(plan), "shell update ~/.zshrc: updates the claude function see the lines: gateway install --dry-run") {
		t.Errorf("changed block row:\n%s", plan)
	}
	lacks(t, plan, "# old")
	lacks(t, plan, "+++ ")

	// The dry run keeps the full diff.
	f.write(".zshrc", strings.Replace(block, "claude() {", "claude() { # old", 1))
	f.install(InstallOptions{Yes: true, DryRun: true})
	contains(t, f.out.String(), "-claude() { # old")
	contains(t, f.out.String(), "+claude() {")
	lacks(t, f.out.String(), "see the lines")

	g := newFake(t, "linux")
	g.install(InstallOptions{DryRun: true}) // a new file: its whole content
	contains(t, g.out.String(), "   # >>> llm-gateway >>>\n")
	contains(t, g.out.String(), "   claude() {\n")
}

// AC38: a block install cannot write is printed in full under Do by hand.
func TestDoByHandKeepsFullBlock(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("SHELL", "/usr/bin/fish")
	f.install(InstallOptions{Yes: true})
	out := f.out.String()
	contains(t, out, "Do by hand\n")
	contains(t, out, "      # >>> llm-gateway >>>\n")
	contains(t, out, "      claude() {\n")
	lacks(t, out, "see the lines")
	noStyle(t, out)
}

// Doctor and uninstall take the colours and nothing else.
func TestStyledDoctorAndUninstallColourOnly(t *testing.T) {
	f := styledFake(t)
	f.install(InstallOptions{Yes: true})
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{})
	out := f.out.String()
	contains(t, out, "\x1b[32m✓\x1b[0m")
	if strings.ContainsAny(out, boxChars) || strings.Contains(out, "llm-gateway installer") {
		t.Errorf("doctor has a box or a banner:\n%s", out)
	}
	f.uninstall(UninstallOptions{Yes: true})
	out = f.out.String()
	contains(t, out, "\x1b[1m")
	if strings.ContainsAny(out, boxChars) || strings.Contains(out, "llm-gateway installer") {
		t.Errorf("uninstall has a box or a banner:\n%s", out)
	}
}

// The terminal check says no to a file, a pipe and /dev/null, and RealEnv leaves the style
// off for an output that is not a terminal or when NO_COLOR is set.
func TestIsattyAndRealEnvStyle(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if isatty(file) {
		t.Fatal("a file taken for a terminal")
	}
	null, _ := os.Open(os.DevNull)
	defer func() { _ = null.Close() }()
	if isatty(null) {
		t.Fatal("/dev/null taken for a terminal")
	}
	if RealEnv("v", strings.NewReader(""), file, nil).Style || RealEnv("v", strings.NewReader(""), &bytes.Buffer{}, nil).Style {
		t.Fatal("style on for an output that is not a terminal")
	}
	if !styleWanted(true, "") || styleWanted(true, "1") || styleWanted(false, "") {
		t.Fatal("styleWanted: want terminal and NO_COLOR empty")
	}
	if RealEnv("v", strings.NewReader(""), file, nil).OpenTTY == nil {
		t.Fatal("RealEnv has no tty opener")
	}
}

// from is s from the first marker on; upTo is s up to it. Both stop the test when it is missing.
func from(t *testing.T, s, marker string) string {
	t.Helper()
	i := strings.Index(s, marker)
	if i < 0 {
		t.Fatalf("no %q in:\n%s", marker, s)
	}
	return s[i:]
}

func upTo(t *testing.T, s, marker string) string {
	t.Helper()
	i := strings.Index(s, marker)
	if i < 0 {
		t.Fatalf("no %q in:\n%s", marker, s)
	}
	return s[:i]
}

// Approval point 8: with --no-shell the full block is still printed under Do by hand,
// outside any box, so the user can paste it.
func TestNoShellPrintsTheBlockByHand(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true, NoShell: true})
	out := f.out.String()
	i := strings.Index(out, "Do by hand")
	if i < 0 {
		t.Fatalf("no Do by hand section:\n%s", out)
	}
	hand := out[i:]
	contains(t, hand, "~/.zshrc")
	for _, l := range strings.Split(strings.TrimSpace(shellBlock(f.env, testClient(), paths(f.env, testClient()), "http://127.0.0.1:7197")), "\n") {
		contains(t, hand, l)
	}
	if b, err := os.ReadFile(filepath.Join(f.env.Home, ".zshrc")); err == nil && strings.Contains(string(b), "llm-gateway") {
		t.Errorf("--no-shell wrote the shell file:\n%s", b)
	}
}

// 053 F1: --yes with no terminal and missing optional dependencies never asks an offer and
// never opens /dev/tty: the offers are skipped, said once, and the install finishes.
func TestYesSkipsOffersWithoutTouchingTTY(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "bwrap")
	delete(f.path, "socat")
	f.env.Interactive = false
	opened := 0
	f.env.OpenTTY = func() (io.Reader, error) { opened++; return nil, errors.New("no /dev/tty") }
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	if opened != 0 {
		t.Fatalf("/dev/tty opened %d times", opened)
	}
	lacks(t, out, "Run it now?")
	lacks(t, out, "no terminal")
	if len(f.run.shells) != 0 {
		t.Fatalf("ran %v", f.run.shells)
	}
	if n := strings.Count(out, "skipped (--yes)"); n != 1 {
		t.Fatalf("skip note said %d times\n%s", n, out)
	}
	containsFlat(t, out, "Offers to install bwrap, socat skipped (--yes). Run gateway install --yes --install-deps to install them, or gateway install to be asked.")

	// --install-deps still runs them.
	g := newFake(t, "linux")
	delete(g.path, "socat")
	g.env.Interactive = false
	g.env.OpenTTY = f.env.OpenTTY
	if code := g.install(InstallOptions{Yes: true, InstallDeps: true}); code != ExitOK {
		t.Fatalf("install-deps exit %d\n%s", code, g.out)
	}
	if len(g.run.shells) != 1 {
		t.Fatalf("install-deps ran %v", g.run.shells)
	}
	lacks(t, g.out.String(), "skipped (--yes)")
}
