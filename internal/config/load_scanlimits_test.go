package config_test

import (
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// Spec 052 AC18, E17: the scan-mode limits have defaults taken from BenchmarkCheckpointScan,
// can be set from the file, and refuse 0 or a bad value like other counts.
func TestLoad_EffectsScanLimits(t *testing.T) {
	cfg, _, err := config.Load(config.Options{Upstreams: specs, LookupEnv: envOf()})
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.Effects.Files
	if f.MaxFiles != 10000 || f.ScanBudget != 2*time.Second || f.BatchSize != 2000 {
		t.Errorf("defaults = %d files, %v, batch %d", f.MaxFiles, f.ScanBudget, f.BatchSize)
	}
	path := writeFile(t, "effects:\n  files:\n    max_files: 500\n    scan_budget: 750ms\n    batch_size: 50\n")
	cfg, _, err = config.Load(config.Options{Path: path, Upstreams: specs, LookupEnv: envOf()})
	if err != nil {
		t.Fatal(err)
	}
	f = cfg.Effects.Files
	if f.MaxFiles != 500 || f.ScanBudget != 750*time.Millisecond || f.BatchSize != 50 {
		t.Errorf("file values = %d files, %v, batch %d", f.MaxFiles, f.ScanBudget, f.BatchSize)
	}
	for _, c := range []struct{ env, key, val string }{
		{"GATEWAY_EFFECTS_FILES_MAX_FILES", "effects.files.max_files", "0"},
		{"GATEWAY_EFFECTS_FILES_MAX_FILES", "effects.files.max_files", "-3"},
		{"GATEWAY_EFFECTS_FILES_BATCH_SIZE", "effects.files.batch_size", "0"},
		{"GATEWAY_EFFECTS_FILES_SCAN_BUDGET", "effects.files.scan_budget", "0s"},
		{"GATEWAY_EFFECTS_FILES_SCAN_BUDGET", "effects.files.scan_budget", "soon"},
	} {
		e := loadError(t, config.Options{LookupEnv: envOf(c.env, c.val)})
		if e.Key != c.key || e.Source != c.env {
			t.Errorf("%s=%s: error = %+v", c.env, c.val, *e)
		}
	}
}
