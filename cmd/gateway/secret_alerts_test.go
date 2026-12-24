package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// Secret alerts from the config to the view's settings (spec 063).

func loadedConfig(t *testing.T, env map[string]string) config.Config {
	t.Helper()
	cfg, _, err := config.Load(config.Options{DefaultPath: "config.yaml", LookupEnv: func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// AC8, AC7: with no config the view's settings hold rules; with enabled false, from the
// file or the env, they hold none.
func TestViewSettings_SecretAlertsSwitch(t *testing.T) {
	off := "capture:\n  secret_alerts:\n    enabled: false\n"
	for name, c := range map[string]struct {
		file *string
		env  map[string]string
		on   bool
	}{
		"no config":     {on: true},
		"off in file":   {file: &off},
		"off in env":    {env: map[string]string{"GATEWAY_CAPTURE_SECRET_ALERTS_ENABLED": "false"}},
		"env over file": {file: &off, env: map[string]string{"GATEWAY_CAPTURE_SECRET_ALERTS_ENABLED": "true"}, on: true},
	} {
		t.Run(name, func(t *testing.T) {
			inTempDir(t, c.file)
			vs := viewSettings(loadedConfig(t, c.env))
			if (vs.Secrets != nil) != c.on {
				t.Errorf("rules set = %v, want %v", vs.Secrets != nil, c.on)
			}
		})
	}
}

// AC7: extra paths, ignored paths and extra patterns reach the rules the view is built with.
func TestViewSettings_SecretAlertsSettingsApply(t *testing.T) {
	file := "capture:\n  secret_alerts:\n    extra_paths: [\"*.vault\"]\n    ignore_paths: [\".env\"]\n" +
		"    extra_patterns:\n      \"Acme key\": \"acme-[0-9]{6}\"\n"
	inTempDir(t, &file)
	rules := viewSettings(loadedConfig(t, nil)).Secrets
	if rules == nil {
		t.Fatal("no rules")
	}
	if !rules.SecretFile("/w/prod.vault") {
		t.Error("the extra path is not a secret file")
	}
	if rules.SecretFile("/w/.env") {
		t.Error("the ignored path is still a secret file")
	}
	if got := rules.Find("key acme-123456 here"); !reflect.DeepEqual(got, []string{"Acme key"}) {
		t.Errorf("Find = %q, want the extra pattern's name", got)
	}
}

// AC7: a bad path or pattern stops the start with the key and the line, never the value.
func TestRun_BadSecretAlertsStopsTheStart(t *testing.T) {
	const head = "log_level: info\ncapture:\n  secret_alerts:\n"
	for name, c := range map[string]struct {
		block, key string
		line       float64
	}{
		"bad pattern": {"    extra_patterns:\n      acme: \"(" + sentinel + "\"\n",
			"capture.secret_alerts.extra_patterns", 5},
		"pattern that matches empty text": {"    extra_patterns:\n      acme: \"(" + sentinel + ")*\"\n",
			"capture.secret_alerts.extra_patterns", 5},
		"bad path": {"    extra_paths: [\"[" + sentinel + "\"]\n", "capture.secret_alerts.extra_paths", 4},
		"bad ignored path": {"    ignore_paths: [\"[" + sentinel + "\"]\n",
			"capture.secret_alerts.ignore_paths", 4},
	} {
		t.Run(name, func(t *testing.T) {
			file := head + c.block
			inTempDir(t, &file)
			g := startGateway(t, options{})
			line := failsBeforeBind(t, g, exitConfig)
			if key, _ := line["key"].(string); !strings.HasPrefix(key, c.key) {
				t.Errorf("key = %v, want %s", line["key"], c.key)
			}
			if line["line"] != c.line {
				t.Errorf("line = %v, want %v", line["line"], c.line)
			}
			noValue(t, g, sentinel)
		})
	}
}
