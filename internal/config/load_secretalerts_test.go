package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
)

func secretAlertsConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadSecretAlerts(t *testing.T, file string, env ...string) (config.SecretAlerts, config.Source) {
	t.Helper()
	opts := config.Options{Upstreams: specs, LookupEnv: envOf(env...)}
	if file != "" {
		opts.Path = secretAlertsConfig(t, file)
	}
	cfg, src, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.SecretAlerts, src
}

// AC8: with no config the alerts are on; an empty block changes nothing.
func TestLoad_SecretAlertsDefaults(t *testing.T) {
	want := config.SecretAlerts{Enabled: true, ExtraPaths: []string{}, IgnorePaths: []string{}}
	for _, file := range []string{"", "capture:\n  secret_alerts:\n", "capture:\n  secret_alerts: {}\n",
		"capture:\n  secret_alerts:\n    extra_paths:\n    ignore_paths: ~\n    extra_patterns:\n"} {
		if got, _ := loadSecretAlerts(t, file); !reflect.DeepEqual(got, want) {
			t.Errorf("file %q: SecretAlerts = %+v, want %+v", file, got, want)
		}
	}
}

const secretAlertsYAML = `capture:
  queue_size: 7
  secret_alerts:
    enabled: false
    extra_paths: [vault.txt, "~/private/"]
    ignore_paths: ["*.pub"]
    extra_patterns:
      zeta: "zz_[0-9]{4,8}"
      acme: "acme_[a-z]+"
`

// AC7: the file's switch, lists and patterns; the patterns are sorted by name.
func TestLoad_SecretAlertsFile(t *testing.T) {
	got, _ := loadSecretAlerts(t, secretAlertsYAML)
	want := config.SecretAlerts{
		ExtraPaths:  []string{"vault.txt", "~/private/"},
		IgnorePaths: []string{"*.pub"},
		ExtraPatterns: []secretscan.Pattern{
			{Name: "acme", Expr: "acme_[a-z]+"},
			{Name: "zeta", Expr: "zz_[0-9]{4,8}"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SecretAlerts = %+v, want %+v", got, want)
	}
}

// AC7: env wins over the file, and its lists are split at commas.
func TestLoad_SecretAlertsEnv(t *testing.T) {
	got, src := loadSecretAlerts(t, secretAlertsYAML,
		"GATEWAY_CAPTURE_SECRET_ALERTS_ENABLED", "true",
		"GATEWAY_CAPTURE_SECRET_ALERTS_EXTRA_PATHS", "one.txt,conf/two",
		"GATEWAY_CAPTURE_SECRET_ALERTS_IGNORE_PATHS", "three.txt",
	)
	if !got.Enabled {
		t.Error("Enabled = false, want true")
	}
	if want := []string{"one.txt", "conf/two"}; !reflect.DeepEqual(got.ExtraPaths, want) {
		t.Errorf("ExtraPaths = %q, want %q", got.ExtraPaths, want)
	}
	if want := []string{"three.txt"}; !reflect.DeepEqual(got.IgnorePaths, want) {
		t.Errorf("IgnorePaths = %q, want %q", got.IgnorePaths, want)
	}
	for _, key := range []string{"enabled", "extra_paths", "ignore_paths"} {
		if !strings.Contains(strings.Join(src.EnvOverrides, " "), "capture.secret_alerts."+key) {
			t.Errorf("EnvOverrides = %q, want capture.secret_alerts.%s", src.EnvOverrides, key)
		}
	}
}

// AC7: a bad setting stops the load with its key and line, never its value. Each file
// marks the bad value with "zzbad" where the value can carry it.
func TestLoad_SecretAlertsErrors(t *testing.T) {
	const block = "capture:\n  secret_alerts:\n"
	const key = "capture.secret_alerts"
	cases := []struct {
		name, body, key, reason string
		line                    int
	}{
		{"block_type", "capture:\n  secret_alerts: zzbad\n", key, "invalid type", 2},
		{"enabled_type", block + "    enabled: [zzbad]\n", key + ".enabled", "invalid type", 3},
		{"enabled_value", block + "    enabled: zzbad\n", key + ".enabled", "invalid value", 3},
		{"extra_paths_type", block + "    extra_paths: zzbad\n", key + ".extra_paths", "invalid type", 3},
		{"ignore_paths_type", block + "    ignore_paths: {a: zzbad}\n", key + ".ignore_paths", "invalid type", 3},
		{"path_item_type", block + "    extra_paths:\n      - [zzbad]\n", key + ".extra_paths", "invalid type", 4},
		{"patterns_type", block + "    extra_patterns: [zzbad]\n", key + ".extra_patterns", "invalid type", 3},
		{"pattern_value_type", block + "    extra_patterns:\n      a: [zzbad]\n", key + ".extra_patterns", "invalid type", 4},
		{"unknown_key", block + "    zzz: zzbad\n", key + ".zzz", "unknown key", 3},
		{"duplicate_key", block + "    enabled: true\n    enabled: true\n", key + ".enabled", "duplicate key", 4},
		{"duplicate_block", block + "    enabled: true\n  secret_alerts: {}\n", key, "duplicate key", 4},
		{"duplicate_pattern", block + "    extra_patterns:\n      a: x1\n      a: zzbad\n", key + ".extra_patterns", "duplicate key", 5},
		{"path_bracket", block + "    extra_paths: [\"zzbad[\"]\n", key + ".extra_paths", "invalid value", 3},
		{"path_star", block + "    ignore_paths: [\"*\"]\n", key + ".ignore_paths", "invalid value", 3},
		{"path_root", block + "    extra_paths: [\"/\"]\n", key + ".extra_paths", "invalid value", 3},
		{"path_empty", block + "    extra_paths: [\"\"]\n", key + ".extra_paths", "invalid value", 3},
		{"path_comma", block + "    extra_paths:\n      - ok\n      - zzbad,b\n", key + ".extra_paths", "invalid value", 5},
		{"regex", block + "    extra_patterns:\n      a: \"zzbad(\"\n", key + ".extra_patterns", "invalid pattern", 4},
		{"regex_empty_match", block + "    extra_patterns:\n      a: \"(zzbad)*\"\n", key + ".extra_patterns", "invalid pattern", 4},
		{"name_empty", block + "    extra_patterns:\n      \"\": zzbad\n", key + ".extra_patterns", "invalid pattern", 4},
		{"name_long", block + "    extra_patterns:\n      " + strings.Repeat("n", 41) + ": zzbad\n", key + ".extra_patterns", "invalid pattern", 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := config.Load(config.Options{Path: secretAlertsConfig(t, tc.body), Upstreams: specs, LookupEnv: envOf()})
			var cerr *config.Error
			if !errors.As(err, &cerr) {
				t.Fatalf("Load() error = %v, want *config.Error", err)
			}
			if cerr.Key != tc.key || cerr.Reason != tc.reason || cerr.Line != tc.line {
				t.Errorf("error = key %q, reason %q, line %d; want %q, %q, %d", cerr.Key, cerr.Reason, cerr.Line, tc.key, tc.reason, tc.line)
			}
			if strings.Contains(err.Error(), "zzbad") {
				t.Errorf("Error() = %q holds the value", err)
			}
		})
	}
}

// AC7: a bad env value names the key and the variable, never the value.
func TestLoad_SecretAlertsEnvError(t *testing.T) {
	for key, value := range map[string]string{"enabled": "zzbad", "extra_paths": "ok,zzbad[", "ignore_paths": "*"} {
		env := "GATEWAY_CAPTURE_SECRET_ALERTS_" + strings.ToUpper(key)
		_, _, err := config.Load(config.Options{Upstreams: specs, LookupEnv: envOf(env, value)})
		var cerr *config.Error
		if !errors.As(err, &cerr) {
			t.Fatalf("%s: Load() error = %v, want *config.Error", env, err)
		}
		if cerr.Key != "capture.secret_alerts."+key || cerr.Source != env || strings.Contains(err.Error(), "zzbad") {
			t.Errorf("%s: error = %q (key %q, source %q)", env, err, cerr.Key, cerr.Source)
		}
	}
}

// AC7, AC8, D3: no rules when off; the rules' key follows every setting.
func TestSecretAlerts_Rules(t *testing.T) {
	on := config.Defaults().SecretAlerts
	off := on
	off.Enabled = false
	if off.Rules("/home/u") != nil {
		t.Error("Rules() of a disabled block is not nil")
	}
	base := on.Rules("/home/u")
	if base == nil {
		t.Fatal("Rules() = nil with the defaults")
	}
	if base.Key() != on.Rules("/home/u").Key() {
		t.Error("Key() differs for the same settings")
	}
	for name, change := range map[string]func(*config.SecretAlerts){
		"extra_paths":    func(s *config.SecretAlerts) { s.ExtraPaths = []string{"vault.txt"} },
		"ignore_paths":   func(s *config.SecretAlerts) { s.IgnorePaths = []string{"vault.txt"} },
		"extra_patterns": func(s *config.SecretAlerts) { s.ExtraPatterns = []secretscan.Pattern{{Name: "a", Expr: "a1"}} },
	} {
		s := on
		change(&s)
		r := s.Rules("/home/u")
		if r == nil {
			t.Fatalf("%s: Rules() = nil", name)
		}
		if r.Key() == base.Key() {
			t.Errorf("%s: Key() did not change", name)
		}
	}
}
