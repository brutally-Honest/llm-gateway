package install

import (
	"os/exec"
	"strings"
	"testing"
)

// pathLine is the guarded PATH line every marker block carries (spec 058 AC4).
const pathLine = `case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac`

// countPathLines is the number of PATH lines in rc.
func countPathLines(rc string) int { return strings.Count(rc, pathLine) }

// Spec 058 AC4: the block carries the guarded PATH line on every OS and for both shells,
// whether or not ~/.local/bin is on PATH when install runs, and before the function.
func TestBlockCarriesPathLine(t *testing.T) {
	cases := []struct{ name, goos, shell, rc string }{
		{"linux zsh", "linux", "/bin/zsh", ".zshrc"},
		{"linux bash", "linux", "/bin/bash", ".bashrc"},
		{"darwin zsh", "darwin", "/bin/zsh", ".zshrc"},
		{"darwin bash", "darwin", "/bin/bash", ".bash_profile"},
	}
	for _, c := range cases {
		for _, onPath := range []bool{true, false} {
			name := c.name + " off PATH"
			if onPath {
				name = c.name + " on PATH"
			}
			t.Run(name, func(t *testing.T) {
				f := newFake(t, c.goos)
				f.setEnv("SHELL", c.shell)
				if !onPath {
					f.setEnv("PATH", "/usr/bin:/bin")
				}
				if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
					t.Fatalf("exit %d\n%s", code, f.out)
				}
				rc := f.read(c.rc)
				if countPathLines(rc) != 1 {
					t.Fatalf("%s: want one PATH line:\n%s", c.rc, rc)
				}
				if strings.Index(rc, pathLine) > strings.Index(rc, "claude()") {
					t.Fatalf("PATH line is after the function:\n%s", rc)
				}
				if strings.Index(rc, markBegin) > strings.Index(rc, pathLine) || strings.Index(rc, pathLine) > strings.Index(rc, markEnd) {
					t.Fatalf("PATH line is outside the markers:\n%s", rc)
				}
			})
		}
	}
}

// Spec 058 AC5 (bug 3): a reinstall run from a shell that already has ~/.local/bin on
// PATH (our own block put it there) keeps the PATH line. The default fake PATH has it.
func TestReinstallWithBinOnPathKeepsPathLine(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newFake(t, goos)
			f.setEnv("PATH", "/usr/bin:/bin") // first install, in a shell without it
			if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			first := f.read(".zshrc")
			f.setEnv("PATH", "/usr/bin:/bin:"+f.env.Home+"/.local/bin") // the new terminal
			f.run.outputs = nil
			if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
				t.Fatalf("reinstall exit %d\n%s", code, f.out)
			}
			rc := f.read(".zshrc")
			if countPathLines(rc) != 1 {
				t.Fatalf("PATH line lost on reinstall:\n%s", rc)
			}
			// The same block, so nothing is rewritten or restarted (ADR 0027).
			if rc != first {
				t.Fatalf("reinstall changed the rc:\n%s\nwant:\n%s", rc, first)
			}
			containsFlat(t, f.out.String(), "shell unchanged")
			if strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc") {
				t.Fatalf("service touched on an unchanged reinstall: %v", f.run.outputs)
			}
		})
	}
}

// Spec 058 E2: the line adds ~/.local/bin once when it is missing and leaves PATH alone
// when it is there, run by /bin/sh as a startup file would run it.
func TestPathLineAddsOnce(t *testing.T) {
	home := t.TempDir()
	bin := home + "/.local/bin"
	for _, c := range []struct{ path, want string }{
		{"/usr/bin:/bin", bin + ":/usr/bin:/bin"},
		{"/usr/bin:" + bin + ":/bin", "/usr/bin:" + bin + ":/bin"},
	} {
		cmd := exec.Command("/bin/sh", "-c", pathLine+`; printf '%s' "$PATH"`)
		cmd.Env = []string{"HOME=" + home, "PATH=" + c.path}
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != c.want {
			t.Fatalf("PATH %q became %q, want %q", c.path, out, c.want)
		}
	}
}

// Spec 058 AC4, ADR 0027: a second install writes the same bytes, says the shell file is
// unchanged and touches the service not at all.
func TestSecondInstallPathBlockUnchanged(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newFake(t, goos)
			f.write(".zshrc", "export A=1\n")
			f.install(InstallOptions{Yes: true})
			first := f.read(".zshrc")
			f.run.outputs = nil
			if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			if got := f.read(".zshrc"); got != first {
				t.Fatalf("second install changed the rc:\n%s\nwant:\n%s", got, first)
			}
			containsFlat(t, f.out.String(), "shell unchanged")
			if strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc") {
				t.Fatalf("service touched on an unchanged reinstall: %v", f.run.outputs)
			}
		})
	}
}

// Spec 058 AC6: uninstall removes the PATH line with the rest of the block, leaving the
// file as it was before install.
func TestUninstallRemovesPathLine(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newFake(t, goos)
			const before = "export A=1\n"
			f.write(".zshrc", before)
			f.install(InstallOptions{Yes: true})
			if countPathLines(f.read(".zshrc")) != 1 {
				t.Fatalf("no PATH line after install:\n%s", f.read(".zshrc"))
			}
			f.answer("y", "n")
			if code := f.uninstall(UninstallOptions{}); code != ExitOK {
				t.Fatalf("uninstall exit %d\n%s", code, f.out)
			}
			if got := f.read(".zshrc"); got != before {
				t.Fatalf("rc after uninstall:\n%q\nwant %q", got, before)
			}
		})
	}
}

// Spec 058 E1: upgrading over a 1.0.0 block without the PATH line is one update of the
// shell file, and its diff shows block lines only (spec 053 F4, F9).
func TestUpgradeFrom100BlockAddsPathLine(t *testing.T) {
	const above = "export ANTHROPIC_API_KEY=sk-above-SECRET"
	const below = "export OPENAI_API_KEY=sk-below-SECRET"
	f := newFake(t, "linux")
	f.write(".zshrc", above+"\n"+below+"\n")
	f.install(InstallOptions{Yes: true})
	rc := f.read(".zshrc")
	old := strings.Replace(rc, pathLine+"\n", "", 1) // a 1.0.0 block on Linux
	if old == rc {
		t.Fatal("no PATH line to strip")
	}
	f.write(".zshrc", "export A=1\n"+old+"export B=2\n")

	// The dry run prints the diff: the new line and the block's markers, no user line.
	f.install(InstallOptions{DryRun: true})
	dry := f.out.String()
	contains(t, dry, "+"+pathLine)
	lacks(t, dry, "SECRET")
	lacks(t, dry, "export A=1")
	lacks(t, dry, "export B=2")

	f.install(InstallOptions{Yes: true})
	out := f.out.String()
	containsFlat(t, out, "updated ~/.zshrc")
	lacks(t, out, "SECRET")
	got := f.read(".zshrc")
	if countPathLines(got) != 1 || !strings.Contains(got, "export B=2\n") || !strings.Contains(got, above) {
		t.Fatalf("rc after upgrade:\n%s", got)
	}
}
