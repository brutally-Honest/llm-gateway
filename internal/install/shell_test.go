package install

import (
	"strings"
	"testing"
)

func TestParseRCFindsDefinitions(t *testing.T) {
	for _, src := range []string{
		"claude() {\n  x\n}\n",
		"claude () {\n  x\n}\n",
		"function claude {\n  x\n}\n",
		"claude()\n{\n  x\n}\n",
		"  claude() { command claude \"$@\"; }\n",
	} {
		f := parseRC("a=1\n"+src+"b=2\n", "claude")
		if len(f.defs) != 1 || f.text(f.defs[0]) != src {
			t.Fatalf("%q: defs %v", src, f.defs)
		}
	}
	if f := parseRC("claudette() {\n}\nalias claude=x\n", "claude"); len(f.defs) != 0 {
		t.Fatalf("false match %v", f.defs)
	}
}

func TestWithBlockReplacesAllDefinitionsOnce(t *testing.T) {
	block := markBegin + "\nNEW\n" + markEnd + "\n"
	// A block and a hand-written function both present: one definition after (AC16).
	src := "a=1\n" + block + "claude() {\n  old\n}\n"
	f := parseRC(src, "claude")
	out, replaced := f.withBlock(block, true)
	if out != "a=1\n"+block || replaced != "claude() {\n  old\n}\n" {
		t.Fatalf("out %q replaced %q", out, replaced)
	}
	// Appending to a file without a trailing blank line adds one, and uninstall drops it.
	f = parseRC("a=1\n", "claude")
	out, _ = f.withBlock(block, false)
	if out != "a=1\n\n"+block {
		t.Fatalf("append %q", out)
	}
	if back := parseRC(out, "claude").withoutBlock(""); back != "a=1\n" {
		t.Fatalf("remove %q", back)
	}
}

func TestUnifiedDiff(t *testing.T) {
	d := unifiedDiff("f", "a\nb\nc\n", "a\nB\nc\n")
	want := "--- f\n+++ f (new)\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"
	if d != want {
		t.Fatalf("diff:\n%s\nwant:\n%s", d, want)
	}
	if unifiedDiff("f", "x\n", "x\n") != "" {
		t.Fatal("diff of equal files")
	}
	long := strings.Repeat("l\n", 20)
	d = unifiedDiff("f", "a\n"+long+"z\n", "A\n"+long+"Z\n")
	if strings.Count(d, "@@ -") != 2 {
		t.Fatalf("want two hunks:\n%s", d)
	}
}

// 053 F9: the shell file's diff shows no line of the user's as context: only the managed
// block's own lines and its markers, whether the block is new, updated, or replaces a
// hand-written function. Nothing else prints a shell diff (uninstall shows a row, F4).
func TestShellDiffShowsNoUserLines(t *testing.T) {
	const above = "export ANTHROPIC_API_KEY=sk-above-SECRET"
	const below = "export OPENAI_API_KEY=sk-below-SECRET"
	noSecret := func(t *testing.T, out string) {
		t.Helper()
		lacks(t, out, "SECRET")
		lacks(t, out, "export A=1")
	}

	// A new block, appended after the user's lines.
	f := newFake(t, "linux")
	f.write(".zshrc", "export A=1\n"+above+"\n")
	f.install(InstallOptions{DryRun: true})
	contains(t, f.out.String(), "+# >>> llm-gateway >>>")
	noSecret(t, f.out.String())

	// An existing block, changed inside, with the user's lines right above and below it.
	f.install(InstallOptions{Yes: true})
	rc := f.read(".zshrc")
	begin := strings.Index(rc, "# >>> llm-gateway >>>")
	end := strings.Index(rc, "# <<< llm-gateway <<<") + len("# <<< llm-gateway <<<\n")
	block := strings.Replace(rc[begin:end], "# >>> llm-gateway >>>\n", "# >>> llm-gateway >>>\n# an old line\n", 1)
	if block == rc[begin:end] {
		t.Fatal("could not change the block")
	}
	f.write(".zshrc", "export A=1\n"+above+"\n"+block+below+"\nexport A=1\n")
	f.install(InstallOptions{DryRun: true})
	dry := f.out.String()
	contains(t, dry, "+++ ~/.zshrc (new)")
	noSecret(t, dry)
	f.install(InstallOptions{Yes: true})
	noSecret(t, f.out.String())
	if got := f.read(".zshrc"); !strings.Contains(got, above) || !strings.Contains(got, below) {
		t.Fatalf("the user's lines were not kept:\n%s", got)
	}

	// A hand-written function replaced: its own lines are the change; its neighbours are not shown.
	h := newFake(t, "linux")
	h.write(".zshrc", above+"\nclaude() {\n  echo mine\n}\n"+below+"\n")
	h.install(InstallOptions{DryRun: true, Yes: true})
	contains(t, h.out.String(), "-  echo mine")
	noSecret(t, h.out.String())

	h.install(InstallOptions{Yes: true})
	h.answer("n")
	h.uninstall(UninstallOptions{})
	noSecret(t, h.out.String())
}
