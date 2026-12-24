package config_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

func loadAccounts(t *testing.T, file string) (config.Config, error) {
	t.Helper()
	cfg, _, err := config.Load(config.Options{Path: writeFile(t, file), Upstreams: specs, LookupEnv: envOf()})
	return cfg, err
}

// AC2, AC9: folders from "~/" or absolute are kept, without a slash at the end.
func TestLoad_Accounts(t *testing.T) {
	long := strings.Repeat("é", 40)
	cases := []struct {
		name, file string
		want       map[string]string
	}{
		{"both forms", "ui:\n  accounts:\n    ~/.claude: work\n    /srv/cc: personal\n",
			map[string]string{"~/.claude": "work", "/srv/cc": "personal"}},
		{"trailing slash", "ui:\n  accounts:\n    ~/.claude/: work\n    /srv/cc//: personal\n",
			map[string]string{"~/.claude": "work", "/srv/cc": "personal"}},
		{"one name twice", "ui:\n  accounts:\n    /a: work\n    /b: work\n", map[string]string{"/a": "work", "/b": "work"}},
		{"forty characters", "ui:\n  accounts:\n    /a: " + long + "\n", map[string]string{"/a": long}},
		{"null block", "ui:\n  accounts:\n", nil},
		{"tilde null block", "ui:\n  accounts: ~\n  enabled: false\n", nil},
		{"empty map", "ui:\n  accounts: {}\n", nil},
		{"no ui block", "log_level: info\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadAccounts(t, tc.file)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(cfg.Accounts, tc.want) {
				t.Errorf("Accounts = %v, want %v", cfg.Accounts, tc.want)
			}
		})
	}
}

// AC9: the other ui keys are still read and checked beside accounts.
func TestLoad_AccountsBesideOtherUIKeys(t *testing.T) {
	cfg, err := loadAccounts(t, "ui:\n  accounts:\n    /a: work\n  enabled: false\n  listen_addr: 127.0.0.1:7555\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Enabled || cfg.UI.ListenAddr != "127.0.0.1:7555" || cfg.Accounts["/a"] != "work" {
		t.Errorf("UI = %+v, Accounts = %v", cfg.UI, cfg.Accounts)
	}
	_, err = loadAccounts(t, "ui:\n  accounts:\n    /a: work\n  nope: 1\n")
	var e *config.Error
	if !errors.As(err, &e) || e.Reason != "unknown key" || e.Key != "ui.nope" || e.Line != 4 {
		t.Errorf("unknown ui key: %v", err)
	}
}

// AC9: a bad folder or name stops the load with an error naming the key and the line,
// never the folder or the name.
func TestLoad_AccountsErrors(t *testing.T) {
	const f, n = "zq-f0lder", "zq-n4me"
	one := func(folder, name string) string { return "ui:\n  accounts:\n    " + folder + ": " + name + "\n" }
	cases := []struct {
		name, file, reason string
		line               int
		secrets            []string
	}{
		{"relative folder", one(f+"/x", n), "invalid value", 3, []string{f, n}},
		{"dot folder", one("./"+f, n), "invalid value", 3, []string{f, n}},
		{"other user's home", one("~"+f+"/x", n), "invalid value", 3, []string{f, n}},
		{"home itself", one(`"~/"`, n), "invalid value", 3, []string{n}},
		{"bare tilde", one(`"~"`, n), "invalid value", 3, []string{n}},
		{"root", one("/", n), "invalid value", 3, []string{n}},
		{"empty folder", one(`""`, n), "invalid value", 3, []string{n}},
		{"empty name", one("/"+f, `""`), "invalid value", 3, []string{f}},
		{"name too long", one("/"+f, n+strings.Repeat("x", 41-len(n))), "invalid value", 3, []string{f, n}},
		{"name unknown", one("/"+f, "unknown"), "invalid value", 3, []string{f, "unknown"}},
		{"name with space around", one("/"+f, `" `+n+`"`), "invalid value", 3, []string{f, n}},
		{"name with a control character", one("/"+f, `"`+n+`\t1"`), "invalid value", 3, []string{f, n}},
		{"null name", one("/"+f, ""), "invalid type", 3, []string{f}},
		{"list name", one("/"+f, "["+n+"]"), "invalid type", 3, []string{f, n}},
		{"accounts is a list", "ui:\n  accounts: [" + n + "]\n", "invalid type", 2, []string{n}},
		{"accounts is a string", "ui:\n  accounts: " + n + "\n", "invalid type", 2, []string{n}},
		{"second line is bad", one("/ok", "fine") + "    " + f + ": " + n + "\n", "invalid value", 4, []string{f, n}},
		{"same folder twice", one("/"+f, n) + "    /" + f + ": " + n + "2\n", "duplicate key", 4, []string{f, n}},
		{"twice by a slash", one("~/"+f, n) + "    ~/" + f + "/: " + n + "2\n", "duplicate key", 4, []string{f, n}},
		{"twice by a double slash", one("/a/"+f, n) + "    /a//" + f + ": " + n + "2\n", "duplicate key", 3, []string{f, n}}, // either line of the pair; this one is the first
		{"accounts block twice", one("/a", n) + "  accounts:\n    /b: x\n", "duplicate key", 4, []string{n}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadAccounts(t, tc.file)
			var e *config.Error
			if !errors.As(err, &e) {
				t.Fatalf("Load() error = %v, want a *config.Error", err)
			}
			if e.Key != "ui.accounts" || e.Reason != tc.reason || e.Line != tc.line {
				t.Errorf("Key %q Reason %q Line %d; want ui.accounts, %q, %d", e.Key, e.Reason, e.Line, tc.reason, tc.line)
			}
			// the file's own path is named by the error and is not a value of the file
			said := strings.ReplaceAll(e.Error(), e.Source, "")
			for _, s := range tc.secrets {
				if strings.Contains(said, s) {
					t.Errorf("error holds %q: %q", s, e.Error())
				}
			}
		})
	}
}

// AC9: a folder under the home folder is the same one written with "~/" or whole.
func TestLoad_AccountsHomeFolder(t *testing.T) {
	load := func(body string) (config.Config, error) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("ui:\n  accounts:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, _, err := config.Load(config.Options{Path: path, Upstreams: specs, LookupEnv: envOf("HOME", "/home/u")})
		return cfg, err
	}
	cfg, err := load("    /home/u/.claude: work\n    /home/user2/.claude: other\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"~/.claude": "work", "/home/user2/.claude": "other"}; !reflect.DeepEqual(cfg.Accounts, want) {
		t.Errorf("Accounts = %v, want %v", cfg.Accounts, want)
	}
	for body, reason := range map[string]string{
		"    /home/u/.claude: a\n    ~/.claude: b\n": "duplicate key",
		"    \"~/zz\\tbad\": a\n":                    "invalid value",
	} {
		var e *config.Error
		if _, err := load(body); !errors.As(err, &e) || e.Key != "ui.accounts" || e.Reason != reason {
			t.Errorf("load(%q) error = %v, want %q", body, err, reason)
		}
	}
}
