package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const launchFile = "4242-launch-0123456789abcdef.json"

// Spec 065 AC11: doctor says whether the installed function tags launches: today's block
// does, an older block and a hand-written function do not, and a folder that cannot be
// written is named with its reason.
func TestDoctorLaunches(t *testing.T) {
	const old = "claude() {\n  command claude --settings x \"$@\"\n}\n"
	check := func(t *testing.T, f *fake, level Level, detail string) {
		t.Helper()
		r, found := results(f)["launches"]
		if !found || r.Level != level || !strings.Contains(r.Detail, detail) || (level == Pass) != (r.Fix == "") {
			t.Fatalf("got %+v, want %s with %q", r, level, detail)
		}
	}
	oldBlock := func(f *fake) {
		rc := parseRC(f.read(".zshrc"), "claude")
		out, _ := rc.withBlock(markBegin+"\n"+old+markEnd+"\n", false)
		f.write(".zshrc", out)
	}
	t.Run("installed now", func(t *testing.T) {
		f := installed(t)
		check(t, f, Pass, "tags each launch")
		if exists(f.paths().Launches) {
			t.Fatal("doctor made the folder")
		}
	})
	t.Run("an older block", func(t *testing.T) {
		f := installed(t)
		oldBlock(f)
		check(t, f, Warn, "does not tag launches: with two or more sessions")
		if code := Doctor(f.env, testClient(), DoctorOptions{}); code != ExitOK {
			t.Fatalf("exit %d: an older function is no failure", code)
		}
	})
	t.Run("hand-written", func(t *testing.T) {
		f := installed(t)
		f.write(".zshrc", old)
		check(t, f, Warn, "does not tag launches")
	})
	t.Run("network effects off", func(t *testing.T) {
		f := installed(t)
		oldBlock(f)
		f.write(".config/llm-gateway/config.yaml", "effects:\n  network:\n    enabled: false\n")
		check(t, f, Pass, "not needed while network effects are off")
	})
	t.Run("folder in the way", func(t *testing.T) {
		f := installed(t)
		f.write(stateRel+"/launches", "a file")
		check(t, f, Warn, "cannot be written: its folder is not a folder of yours")
	})
	t.Run("no function", func(t *testing.T) {
		f := installed(t)
		f.write(".zshrc", "a=1\n")
		if r, found := results(f)["launches"]; found {
			t.Fatalf("got %+v; the function check covers this", r)
		}
	})
}

// Spec 065 AC12: uninstall removes the launches folder, copies of the settings file, and
// purge the state folder around it. A folder with anything else in it is kept and named.
func TestUninstallLaunches(t *testing.T) {
	for _, purge := range []bool{false, true} {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		file := f.write(stateRel+"/launches/"+launchFile, "{}")
		if code := f.uninstall(UninstallOptions{Yes: true, Purge: purge}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		containsFlat(t, f.out.String(), "launches ~/.local/state/llm-gateway/launches")
		if exists(filepath.Dir(file)) {
			t.Fatalf("purge %v: the folder is still there", purge)
		}
		if purge && exists(filepath.Join(f.env.Home, stateRel)) {
			t.Fatal("purge kept the state folder")
		}
	}
	for _, purge := range []bool{false, true} {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		file := f.write(stateRel+"/launches/"+launchFile, "{}")
		mine := f.write(stateRel+"/launches/notes.txt", "mine")
		if code := f.uninstall(UninstallOptions{Yes: true, Purge: purge}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		if !exists(file) || !exists(mine) {
			t.Fatalf("purge %v deleted a folder with a user's file in it", purge)
		}
		containsFlat(t, keepSection(f.out.String()), map[bool]string{
			false: "~/.local/state/llm-gateway/launches (holds files the gateway did not make)",
			true:  "~/.local/state/llm-gateway (holds files the gateway did not make; delete it by hand)",
		}[purge])
	}
}

// Spec 065: the function pasted by hand is recognised whole, so a later install replaces all
// of it: no line of it but the last is only a closing brace.
func TestParseRC_TaggingFunctionByHand(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "block-linux.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	fn := s[strings.Index(s, "claude() {"):strings.Index(s, markEnd)]
	f := parseRC("a=1\n"+fn+"b=2\n", "claude")
	if len(f.defs) != 1 || f.text(f.defs[0]) != fn {
		t.Fatalf("defs %v of\n%s", f.defs, fn)
	}
}
