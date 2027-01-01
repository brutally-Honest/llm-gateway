package install

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/configedit"
)

const installedConfig = ".config/llm-gateway/config.yaml"

// keptDays is the number the written config loads with.
func keptDays(t *testing.T, f *fake) int {
	t.Helper()
	cfg, err := testLoadConfig(f.env.Home)(filepath.Join(f.env.Home, installedConfig))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Capture.KeepDays
}

// AC1, AC4: Enter takes 30, a number and "forever" are taken, a wrong answer is asked again
// three times in all, and the end of the input keeps everything.
func TestInstallKeepQuestion(t *testing.T) {
	for _, c := range []struct {
		name    string
		answers []string
		days    int
		asked   int
		says    string
	}{
		{"enter", []string{"", "y"}, 30, 1, "Data is kept for 30 days"},
		{"a number", []string{"14", "y"}, 14, 1, "Data is kept for 14 days"},
		{"the most", []string{"36500", "y"}, 36500, 1, "Data is kept for 36500 days"},
		{"forever", []string{"forever", "y"}, 0, 1, "Data is kept forever"},
		{"wrong then right", []string{"0", "36501", "7", "y"}, 7, 3, "Data is kept for 7 days"},
		{"three wrong", []string{"0", "-1", "a week", "y"}, 0, 3, "3 answers were not a number of days, so data is kept forever."},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "linux")
			f.answer(c.answers...)
			if code := f.install(InstallOptions{}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			out := f.out.String()
			if n := strings.Count(out, "How many days of data should the gateway keep? [30, or forever]"); n != c.asked {
				t.Errorf("asked %d times, want %d\n%s", n, c.asked, out)
			}
			containsFlat(t, out, "Older sessions are deleted for good, whole, by their last activity.")
			containsFlat(t, out, c.says)
			if got := keptDays(t, f); got != c.days {
				t.Errorf("config keeps %d, want %d", got, c.days)
			}
			if c.days == 0 {
				contains(t, f.read(installedConfig), "\n  # keep_days: 30\n")
			}
		})
	}
	t.Run("end of input", func(t *testing.T) {
		f := newFake(t, "linux")
		p := f.paths()
		f.env.In = strings.NewReader("")
		if got := chooseKeep(f.env, p, InstallOptions{}); got.days != 0 {
			t.Fatalf("days %d", got.days)
		}
		containsFlat(t, f.out.String(), "No answer, so data is kept forever.")
	})
}

// AC3: --yes, a dry run and no terminal ask nothing and keep everything; --keep-days
// answers instead.
func TestInstallKeepWithoutAsking(t *testing.T) {
	days := func(n int) *int { return &n }
	for _, c := range []struct {
		name string
		o    InstallOptions
		days int
	}{
		{"yes", InstallOptions{Yes: true}, 0},
		{"yes and a number", InstallOptions{Yes: true, KeepDays: days(14)}, 14},
		{"yes and forever", InstallOptions{Yes: true, KeepDays: days(0)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "linux")
			f.env.Interactive = false
			if code := f.install(c.o); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			lacks(t, f.out.String(), keepQuestion)
			if got := keptDays(t, f); got != c.days {
				t.Errorf("config keeps %d, want %d", got, c.days)
			}
			if c.days == 0 {
				containsFlat(t, f.out.String(), "Data is kept forever")
			}
		})
	}
	t.Run("dry run", func(t *testing.T) {
		f := newFake(t, "linux")
		f.env.Interactive = false
		before := f.snapshot()
		if code := f.install(InstallOptions{DryRun: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		lacks(t, f.out.String(), keepQuestion)
		contains(t, f.out.String(), "# keep_days: 30")
		containsFlat(t, f.out.String(), "Data is kept forever")
		if len(f.snapshot()) != len(before) {
			t.Error("a dry run wrote")
		}
	})
}

// AC2, R1: with a config there, nothing is asked and keep_days is not touched, with the
// flag or without it.
func TestInstallKeepExistingConfig(t *testing.T) {
	for _, c := range []struct{ name, extra, says, flagSays string }{
		{"not set", "", "Data is kept forever", "run: gateway keep-days 14"},
		{"set", "  keep_days: 90\n", "Data is kept for 90 days", "run: gateway keep-days 14"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "linux")
			dir := filepath.Join(f.env.Home, ".local/share/llm-gateway")
			text := "capture:\n  dir: " + dir + "\n" + c.extra
			f.write(installedConfig, text)
			f.write(".local/share/llm-gateway/gateway.db", "x")
			f.answer("y")
			if code := f.install(InstallOptions{}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			lacks(t, f.out.String(), keepQuestion)
			containsFlat(t, f.out.String(), c.says)
			containsFlat(t, f.out.String(), "gateway keep-days")
			n := 14
			if code := f.install(InstallOptions{Yes: true, KeepDays: &n}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			containsFlat(t, f.out.String(), c.flagSays)
			if got := f.read(installedConfig); got != text {
				t.Errorf("config changed:\n%s", got)
			}
		})
	}
}

// storedFake is a machine whose store is there without a config, and what install was asked
// about it.
func storedFake(t *testing.T, plan StorePlan, planErr error) (*fake, *[]int) {
	t.Helper()
	f := newFake(t, "linux")
	f.write(".local/share/llm-gateway/gateway.db", strings.Repeat("x", 2048))
	asked := &[]int{}
	f.env.PlanStore = func(dir string, days int) (StorePlan, error) {
		if dir != filepath.Join(f.env.Home, ".local/share/llm-gateway") {
			t.Errorf("planned %s", dir)
		}
		*asked = append(*asked, days)
		if days > 0 && planErr != nil {
			return StorePlan{}, planErr
		}
		return plan, nil
	}
	return f, asked
}

// AC5, R3: over a store that holds data the question says how much, and a number is written
// only after a preview and a yes.
func TestInstallKeepOverAStore(t *testing.T) {
	plan := StorePlan{Total: 5, Sessions: 3, Calls: 40, Deletes: true}
	const preview = "Keeping 30 days would delete from the store in ~/.local/share/llm-gateway: 3 of 5 sessions, 40 calls"
	for _, c := range []struct {
		name    string
		answers []string
		days    int
	}{
		{"yes", []string{"", "y", "y"}, 30},
		{"no", []string{"", "n", "y"}, 0},
		{"enter at the yes", []string{"", "", "y"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := storedFake(t, plan, nil)
			f.answer(c.answers...)
			if code := f.install(InstallOptions{}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			containsFlat(t, f.out.String(), "already holds 2.0 KiB (5 sessions).")
			containsFlat(t, f.out.String(), preview)
			if got := keptDays(t, f); got != c.days {
				t.Errorf("config keeps %d, want %d\n%s", got, c.days, f.out)
			}
		})
	}
	t.Run("forever plans nothing", func(t *testing.T) {
		f, asked := storedFake(t, plan, nil)
		f.answer("forever", "y")
		f.install(InstallOptions{})
		if len(*asked) != 1 || (*asked)[0] != 0 {
			t.Errorf("planned %v", *asked)
		}
		if got := keptDays(t, f); got != 0 {
			t.Errorf("config keeps %d", got)
		}
	})
	t.Run("flag with --yes", func(t *testing.T) {
		f, _ := storedFake(t, plan, nil)
		n := 30
		if code := f.install(InstallOptions{Yes: true, KeepDays: &n}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		containsFlat(t, f.out.String(), preview)
		if got := keptDays(t, f); got != 30 {
			t.Errorf("config keeps %d", got)
		}
	})
	t.Run("flag without --yes asks", func(t *testing.T) {
		f, _ := storedFake(t, plan, nil)
		n := 30
		f.answer("n", "y")
		f.install(InstallOptions{KeepDays: &n})
		containsFlat(t, f.out.String(), "Keep data for 30 days? [y/N]")
		if got := keptDays(t, f); got != 0 {
			t.Errorf("config keeps %d", got)
		}
	})
	t.Run("the plan cannot be made", func(t *testing.T) {
		f, _ := storedFake(t, plan, errors.New("schema older than gateway"))
		n := 30
		if code := f.install(InstallOptions{Yes: true, KeepDays: &n}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		containsFlat(t, f.out.String(), "(schema older than gateway), so data is kept forever. After the install, run: gateway keep-days 30")
		if got := keptDays(t, f); got != 0 {
			t.Errorf("config keeps %d", got)
		}
	})
}

// The comment a "forever" config holds is the line a later save switches on, and off again.
func TestStarterConfigKeepRoundTrip(t *testing.T) {
	forever := string(defaultConfig(true, "/d", 0))
	on, why := configedit.SetKeepDays(forever, 14)
	if why != "" || on != strings.Replace(forever, "  # keep_days: 30\n", "  keep_days: 14\n", 1) || on == forever {
		t.Fatalf("%q\n%s", why, on)
	}
	with := string(defaultConfig(true, "/d", 14))
	if with != on {
		t.Errorf("a number is not written as a later save writes it:\n%s", with)
	}
	off, why := configedit.SetKeepDays(with, 0)
	if why != "" || !strings.Contains(off, "\n  # keep_days: 14\n") {
		t.Fatalf("%q\n%s", why, off)
	}
}

// AC6: doctor shows the number or "forever", and the number the running gateway has from its
// environment.
func TestDoctorKeepDays(t *testing.T) {
	f := installed(t)
	check := func(want string) {
		t.Helper()
		f.out.Reset()
		Doctor(f.env, testClient(), DoctorOptions{})
		r := results(f)["keep-days"]
		if r.Level != Pass || r.Detail != want {
			t.Errorf("%+v, want %q", r, want)
		}
	}
	check("forever (change it: gateway keep-days)")
	path := filepath.Join(f.env.Home, installedConfig)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, why := configedit.SetKeepDays(string(data), 30)
	if why != "" {
		t.Fatal(why)
	}
	f.write(installedConfig, text)
	check("30 days (change it: gateway keep-days)")
	f.env.Fetch = func(string) (string, error) {
		return `{"status":"ok","keep":{"days":7,"source":"environment","next_cleanup":null}}`, nil
	}
	check("7 days (set by GATEWAY_CAPTURE_KEEP_DAYS, which wins over the config file)")
}

// R3: a database behind a symlink is one the gateway opens, so it is previewed like any other.
func TestInstallKeepOverASymlinkedStore(t *testing.T) {
	f := newFake(t, "linux")
	real := f.write("elsewhere/gateway.db", "x")
	dir := filepath.Join(f.env.Home, ".local/share/llm-gateway")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "gateway.db")); err != nil {
		t.Fatal(err)
	}
	n := 30
	if got := chooseKeep(f.env, f.paths(), InstallOptions{Yes: true, KeepDays: &n}); got.days != 0 {
		t.Fatalf("days %d written with no preview", got.days)
	}
}

// R3: a symlink that leads nowhere now may lead to a disk that is not connected, so no number
// is written unseen; a folder that is simply not there holds nothing.
func TestInstallKeepOverADanglingLink(t *testing.T) {
	n := 30
	for name, link := range map[string]string{"the database": "gateway.db", "the folder": "", "nothing there": "-"} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "linux")
			dir, want := filepath.Join(f.env.Home, ".local/share/llm-gateway"), 30
			if link != "-" {
				want = 0
				at := filepath.Join(dir, link)
				if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(f.env.Home, "not-connected"), at); err != nil {
					t.Fatal(err)
				}
			}
			if got := chooseKeep(f.env, f.paths(), InstallOptions{Yes: true, KeepDays: &n}); got.days != want {
				t.Errorf("days %d, want %d\n%s", got.days, want, f.out)
			}
		})
	}
}

// AC3, R3: with no terminal and no --yes, --keep-days is taken over a store only when nothing
// would go now.
func TestInstallKeepFlagWithNoTerminal(t *testing.T) {
	n := 30
	for name, c := range map[string]struct {
		plan StorePlan
		days int
	}{
		"nothing goes":   {StorePlan{Total: 5}, 30},
		"something goes": {StorePlan{Total: 5, Sessions: 3, Deletes: true}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := storedFake(t, c.plan, nil)
			f.env.Interactive = false
			if got := chooseKeep(f.env, f.paths(), InstallOptions{KeepDays: &n}); got.days != c.days {
				t.Errorf("days %d, want %d\n%s", got.days, c.days, f.out)
			}
		})
	}
}
