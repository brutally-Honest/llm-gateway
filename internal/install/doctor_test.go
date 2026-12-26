package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/startup"
)

func installed(t *testing.T) *fake {
	t.Helper()
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	f.write(".local/share/llm-gateway/store.db", "data")
	f.path["gateway"] = true
	lp := f.env.LookPath
	f.env.LookPath = func(cmd string) (string, error) {
		if cmd == "gateway" && f.path["gateway"] {
			return filepath.Join(f.env.Home, ".local", "bin", "gateway"), nil
		}
		return lp(cmd)
	}
	return f
}

func results(f *fake) map[string]Result {
	out := map[string]Result{}
	for _, r := range Diagnose(f.env, testClient()) {
		out[r.ID] = r
	}
	return out
}

// Spec 052 AC5, E7: with capture off the gateway starts neither the proxies nor the UI,
// so doctor does not check them, whatever the config says about effects and the UI, and
// an otherwise healthy install exits 0.
func TestDoctorCaptureOffSkipsProxyAndUIListeners(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".config/llm-gateway/config.yaml", "capture:\n  enabled: false\neffects:\n  network:\n    enabled: true\nui:\n  enabled: true\n")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	f.path["gateway"] = true
	f.env.Dial = func(addr string) bool { return addr == "127.0.0.1:7197" }
	got := results(f)
	for _, id := range []string{"listener-ui", "listener-http-proxy", "listener-socks"} {
		if r, ok := got[id]; ok {
			t.Errorf("%s checked with capture off: %+v", id, r)
		}
	}
	if r, ok := got["listener-api"]; !ok || r.Level != Pass {
		t.Errorf("listener-api = %+v, want pass", r)
	}
	f.out.Reset()
	if code := Doctor(f.env, testClient(), DoctorOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
}

// Spec 052 AC6, D6: doctor hands the client's check the document Settings gives for the
// current config, with the sandbox flag the preflight it just ran gives, and fails with the
// reason and the fix when the check names a difference.
func TestDoctorSettingsComparedWithCurrentConfig(t *testing.T) {
	f := installed(t)
	c := testClient()
	var want []byte
	c.CheckSettings = func(_, w []byte, _ config.Config) string {
		want = w
		return "HTTPS_PROXY is http://127.0.0.1:7198, the config gives none"
	}
	got := map[string]Result{}
	for _, r := range Diagnose(f.env, c) {
		got[r.ID] = r
	}
	cfg := config.Defaults()
	if string(want) != string(c.Settings(cfg, true)) { // the fake linux machine has bwrap, socat, apparmor
		t.Fatalf("want document %s", want)
	}
	if r := got["settings"]; r.Level != Fail || !strings.Contains(r.Detail, "the config gives none") || !strings.Contains(r.Fix, "gateway install") {
		t.Fatalf("settings = %+v", r)
	}
}

// With a config that does not load, the settings are not compared against the defaults and
// the fix is not "run gateway install" (it refuses an invalid config).
func TestDoctorSettingsNotComparedWhenConfigFails(t *testing.T) {
	f := installed(t)
	f.env.LoadConfig = func(string) (config.Config, error) { return config.Config{}, fmt.Errorf("bad key") }
	c := testClient()
	c.CheckSettings = func(_, _ []byte, _ config.Config) string { t.Error("compared against defaults"); return "x" }
	for _, r := range Diagnose(f.env, c) {
		if r.ID == "settings" && (r.Level != Warn || !strings.Contains(r.Detail, "not checked") || strings.Contains(r.Fix, "gateway install")) {
			t.Fatalf("settings = %+v", r)
		}
	}
}

// Spec 070 AC19: a settings file without the client's hint variable is reported as a warning
// with the fix "gateway install", and doctor still exits 0. A file that has it passes.
func TestDoctorHintHeadersMissingIsAWarning(t *testing.T) {
	f := installed(t)
	c := testClient()
	c.HintAdvice = func([]byte) string { return "CLAUDE_CODE_GATEWAY_HINT_HEADERS is not set, the config gives 1" }
	f.out.Reset()
	if code := Doctor(f.env, c, DoctorOptions{}); code != ExitOK {
		t.Fatalf("exit %d: a missing hint variable turned doctor red\n%s", code, f.out)
	}
	got := map[string]Result{}
	for _, r := range Diagnose(f.env, c) {
		got[r.ID] = r
	}
	r := got["settings-hint"]
	if r.Level != Warn || !strings.Contains(r.Detail, "CLAUDE_CODE_GATEWAY_HINT_HEADERS is not set, the config gives 1") || !strings.Contains(r.Fix, "gateway install") {
		t.Fatalf("settings-hint = %+v", r)
	}
	if got["settings"].Level != Pass {
		t.Fatalf("settings = %+v: the hint variable alone must not fail the settings check", got["settings"])
	}

	c.HintAdvice = func([]byte) string { return "" }
	if r := resultsWith(f, c)["settings-hint"]; r.Level != Pass {
		t.Fatalf("settings-hint with the variable = %+v", r)
	}
}

// The hint row keeps the --json shape of the other checks.
func TestDoctorHintHeadersJSON(t *testing.T) {
	f := installed(t)
	c := testClient()
	c.HintAdvice = func([]byte) string { return "CLAUDE_CODE_GATEWAY_HINT_HEADERS is 0, the config gives 1" }
	f.out.Reset()
	Doctor(f.env, c, DoctorOptions{JSON: true})
	var doc struct {
		OK     bool                         `json:"ok"`
		Checks []map[string]json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if !doc.OK {
		t.Fatal("ok is false for a warning")
	}
	for _, ch := range doc.Checks {
		var id string
		_ = json.Unmarshal(ch["id"], &id)
		if id != "settings-hint" {
			continue
		}
		var level string
		_ = json.Unmarshal(ch["level"], &level)
		if level != "warn" || len(ch) != 6 {
			t.Fatalf("settings-hint: level %s, keys %d, want warn with 6 keys", level, len(ch))
		}
		return
	}
	t.Fatal("no settings-hint row in the JSON")
}

// resultsWith is results for a client c, not the test client.
func resultsWith(f *fake, c Client) map[string]Result {
	out := map[string]Result{}
	for _, r := range Diagnose(f.env, c) {
		out[r.ID] = r
	}
	return out
}

// A fresh install passes every check that matters, and doctor exits 0.
func TestDoctorAllPass(t *testing.T) {
	f := installed(t)
	for id, r := range results(f) {
		if r.Level != Pass {
			t.Errorf("%s: %s %s", id, r.Level, r.Detail)
		}
		if !strings.HasPrefix(r.Link, DocsURL+"#check-") {
			t.Errorf("%s: link %s", id, r.Link)
		}
	}
	f.out.Reset()
	if code := Doctor(f.env, testClient(), DoctorOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
}

// healthzFake serves body for the API's /healthz through Env.Fetch.
func healthzFake(f *fake, body string) {
	f.env.Fetch = func(url string) (string, error) {
		if url == "http://127.0.0.1:7197/healthz" {
			return body, nil
		}
		return "", os.ErrDeadlineExceeded
	}
}

// Spec 045 D11: doctor reports what capture has lost, from the /healthz body.
func TestDoctorCaptureHealth(t *testing.T) {
	const okBody = `{"status":"ok","since":"2026-11-26T09:00:00Z","lost":0,"counts":{"hook_events_dropped":0,"captures_dropped":0,"store_write_failures":0,"blob_write_failures":0}}`
	const badBody = `{"status":"degraded","since":"2026-11-26T09:00:00Z","lost":7,"counts":{"hook_events_dropped":0,"captures_dropped":5,"store_write_failures":2,"blob_write_failures":0},"reason":"captures dropped, store writes failed"}`

	f := installed(t)
	healthzFake(f, okBody)
	r := results(f)["capture-health"]
	if r.Level != Pass || r.Detail != "no capture data lost since 2026-11-26T09:00:00Z" || r.Name != "Capture health" {
		t.Fatalf("ok: %+v", r)
	}
	f.out.Reset()
	if code := Doctor(f.env, testClient(), DoctorOptions{}); code != ExitOK || !strings.Contains(f.out.String(), "Capture health") || !strings.Contains(f.out.String(), "no capture data lost since 2026-11-26T09:00:00Z") {
		t.Fatalf("plain ok: exit %d\n%s", code, f.out)
	}

	healthzFake(f, badBody)
	r = results(f)["capture-health"]
	wantDetail := "7 lost since 2026-11-26T09:00:00Z: captures dropped, store writes failed (hook events dropped 0, captures dropped 5, store writes failed 2, blob writes failed 0)"
	if r.Level != Warn || r.Detail != wantDetail || !strings.Contains(r.Fix, "docs/observability.md, Capture health") {
		t.Fatalf("degraded: %+v", r)
	}
	f.out.Reset()
	if code := Doctor(f.env, testClient(), DoctorOptions{}); code != ExitOK { // a warn is not a fail
		t.Fatalf("degraded exit %d", code)
	}
	if !strings.Contains(squash(f.out.String()), wantDetail) {
		t.Fatalf("plain output lacks the degraded line:\n%s", f.out)
	}
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{JSON: true})
	var js struct{ Checks []Result }
	if err := json.Unmarshal(f.out.Bytes(), &js); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range js.Checks {
		found = found || (c.ID == "capture-health" && c.Level == Warn)
	}
	if !found {
		t.Fatalf("json output lacks capture-health warn:\n%s", f.out)
	}

	// An older gateway's body, or garbage, or no answer: no result, no failure.
	for _, body := range []string{`{"status":"ok"}`, `not json`, ``} {
		healthzFake(f, body)
		if r, ok := results(f)["capture-health"]; ok {
			t.Errorf("body %q gave %+v", body, r)
		}
	}
	f.env.Fetch = nil
	if _, ok := results(f)["capture-health"]; ok {
		t.Error("nil Fetch gave a capture-health result")
	}
}

// Each check fails (or warns) when what it checks is broken, with a fix and a link; a
// fail makes doctor exit non-zero (spec AC21, AC22).
func TestDoctorEachCheckFails(t *testing.T) {
	cases := []struct {
		id     string
		level  Level
		break_ func(f *fake)
	}{
		{"platform", Fail, func(f *fake) { f.env.GOARCH = "386" }},
		{"client", Fail, func(f *fake) { delete(f.path, "claude") }},
		{"service-manager", Fail, func(f *fake) { f.svc.ok = false }},
		{"service", Fail, func(f *fake) { f.svc.running = false }},
		{"shell", Warn, func(f *fake) { f.setEnv("SHELL", "/usr/bin/fish") }},
		{"git", Warn, func(f *fake) { delete(f.path, "git") }},
		{"bwrap", Warn, func(f *fake) { delete(f.path, "bwrap") }},
		{"socat", Warn, func(f *fake) { delete(f.path, "socat") }},
		{"apparmor", Warn, func(f *fake) { f.restrictUserns() }},
		{"docker", Warn, func(f *fake) { delete(f.path, "docker") }},
		{"binary", Fail, func(f *fake) {
			f.path["gateway"] = false
			_ = os.Remove(filepath.Join(f.env.Home, ".local/bin/gateway"))
		}},
		{"config", Fail, func(f *fake) { f.write(".config/llm-gateway/config.yaml", "listen_addr: 0.0.0.0:7197\n") }},
		{"listener-api", Fail, func(f *fake) { f.healthy = false }},
		{"listener-http-proxy", Fail, func(f *fake) { f.env.Dial = func(string) bool { return false } }},
		{"identity", Fail, func(f *fake) { f.identityErr = identity.NotAnswering }},
		{"settings", Fail, func(f *fake) { f.write(".config/llm-gateway/claude-settings.json", "{}") }},
		{"function", Fail, func(f *fake) { f.write(".zshrc", f.read(".zshrc")+"claude() {\n  x\n}\n") }},
		{"hooks", Fail, func(f *fake) {
			f.env.HTTPStatus = func(url string) (int, error) {
				if strings.Contains(url, "hooks") {
					return 404, nil
				}
				return 200, nil
			}
		}},
		{"store", Warn, func(f *fake) { f.env.FreeBytes = func(string) (uint64, bool) { return 1 << 20, true } }},
		{"leftover", Warn, func(f *fake) { f.write(".bashrc", "claude() {\n  x\n}\n") }},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			f := installed(t)
			c.break_(f)
			r := results(f)[c.id]
			if r.Level != c.level || r.Fix == "" || r.Link == "" {
				t.Fatalf("%s: got %+v, want %s with a fix", c.id, r, c.level)
			}
			f.out.Reset()
			code := Doctor(f.env, testClient(), DoctorOptions{})
			if (c.level == Fail) != (code != ExitOK) {
				t.Fatalf("exit %d for a %s\n%s", code, c.level, f.out)
			}
		})
	}
}

func TestDoctorServiceStates(t *testing.T) {
	f := installed(t)
	f.svc.running = false
	if r := results(f)["service"]; r.Level != Fail || r.Detail != "loaded, not running" {
		t.Fatalf("%+v", r)
	}
	_ = os.Remove(f.svc.File(f.paths()))
	if r := results(f)["service"]; r.Level != Fail || !strings.Contains(r.Detail, "not found") {
		t.Fatalf("%+v", r)
	}
	// Installed with --no-service: a warning, not a fail.
	n := newFake(t, "linux")
	n.install(InstallOptions{Yes: true, NoService: true})
	if r := results(n)["service"]; r.Level != Warn {
		t.Fatalf("%+v", r)
	}
	// A hand-made unit is an older install left over.
	h := newFake(t, "linux")
	h.write(".config/systemd/user/llm-gateway.service", "[Service]\n")
	if r := results(h)["leftover"]; r.Level != Warn || !strings.Contains(r.Detail, "not made by install") {
		t.Fatalf("%+v", r)
	}
}

func TestDoctorJSON(t *testing.T) {
	f := installed(t)
	f.healthy = false
	f.out.Reset()
	if code := Doctor(f.env, testClient(), DoctorOptions{JSON: true}); code != ExitStopped {
		t.Fatalf("exit %d", code)
	}
	var doc struct {
		OK     bool     `json:"ok"`
		Checks []Result `json:"checks"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if doc.OK || len(doc.Checks) < 15 {
		t.Fatalf("ok %v, %d checks", doc.OK, len(doc.Checks))
	}
}

// After uninstall, doctor shows the install gone and the data kept.
func TestDoctorAfterUninstall(t *testing.T) {
	f := installed(t)
	f.uninstall(UninstallOptions{Yes: true})
	r := results(f)
	if r["service"].Level != Fail || r["function"].Level != Fail || r["settings"].Level != Fail {
		t.Fatalf("service %s, function %s, settings %s", r["service"].Level, r["function"].Level, r["settings"].Level)
	}
	if r["store"].Level != Pass || !strings.Contains(r["store"].Detail, "4 B used") {
		t.Fatalf("store %+v", r["store"])
	}
}

// curl is not a gateway requirement any more: the claude function runs `gateway probe`, so
// preflight has no curl row and a machine without curl on PATH passes the required checks
// and installs (spec 053 AC14).
func TestNoCurlRequirement(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "curl")
	p := runPreflight(f.env, testClient(), checkOpts{})
	if _, ok := p.dep("curl"); ok {
		t.Error("preflight still has a curl row")
	}
	if missing := p.MissingRequired(); len(missing) != 0 {
		t.Errorf("required checks missing without curl: %+v", missing)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install without curl: exit %d\n%s", code, f.out)
	}
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{})
	if _, ok := results(f)["curl"]; ok {
		t.Error("doctor still has a curl row")
	}
}

// Every link doctor prints lands on a "### Check: <id>" section of docs/install.md, and
// no two checks share an id, on either OS (spec AC21, AC26).
func TestDoctorLinksMatchDocs(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "install.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, goos := range []string{"linux", "darwin"} {
		f := installed(t)
		f.env.GOOS = goos
		f.env.Service = &fakeService{systemd: systemd{env: f.env}, ok: true, running: true, enabled: true}
		seen := map[string]bool{}
		for _, r := range Diagnose(f.env, testClient()) {
			if seen[r.ID] {
				t.Errorf("%s: id %s twice", goos, r.ID)
			}
			seen[r.ID] = true
			id := strings.TrimPrefix(r.Link, DocsURL+"#check-")
			if !strings.Contains(string(doc), "\n### Check: "+id+"\n") {
				t.Errorf("%s: %s links to #check-%s, which docs/install.md lacks", goos, r.ID, id)
			}
		}
	}
}

// The UI listener is checked on its own health route, /api/health, which the UI serves;
// it has no /healthz (found on the real-machine check).
func TestDoctorUIUsesItsHealthRoute(t *testing.T) {
	f := installed(t)
	f.env.HTTPStatus = func(url string) (int, error) {
		if strings.Contains(url, ":7199/") && !strings.HasSuffix(url, "/api/health") {
			return 404, nil
		}
		return 200, nil
	}
	if r := results(f)["listener-ui"]; r.Level != Pass {
		t.Fatalf("%+v", r)
	}
	f.env.HTTPStatus = func(url string) (int, error) {
		if strings.Contains(url, ":7199/") {
			return 0, os.ErrDeadlineExceeded
		}
		return 200, nil
	}
	// API up, UI silent, no start time to read: most likely the gateway is still starting, so a warn.
	r := results(f)["listener-ui"]
	if r.Level != Warn || !strings.Contains(r.Detail, "most likely warming up") || !strings.Contains(r.Fix, "may still be starting") {
		t.Fatalf("%+v", r)
	}
	lacksUIWarmupClaim(t, r)
}

// lacksUIWarmupClaim fails when a UI-listener Fix claims a start-up warm-up or a 30 s wait:
// the UI serves as soon as it binds (spec 030).
func lacksUIWarmupClaim(t *testing.T, r Result) {
	t.Helper()
	for _, bad := range []string{"30 s", "warm-up"} {
		if strings.Contains(r.Fix, bad) {
			t.Fatalf("Fix claims %q: %+v", bad, r)
		}
	}
}

// A UI that does not answer while the API does is warming up for the first 120 s after
// the gateway's start (a warn, "about N s"), and broken after (a fail); with the API down
// too it is a plain fail (user request after the real-machine check, D26).
func TestDoctorUIWarmingUp(t *testing.T) {
	now := time.Unix(1_795_185_000, 0)
	setup := func(sinceStart time.Duration, apiUp bool) Result {
		f := installed(t)
		f.env.Now = func() time.Time { return now }
		f.env.HTTPStatus = func(url string) (int, error) {
			if strings.Contains(url, ":7199/") || (!apiUp && strings.Contains(url, ":7197/")) {
				return 0, os.ErrDeadlineExceeded
			}
			return 200, nil
		}
		f.env.Fetch = func(url string) (string, error) {
			if url == "http://127.0.0.1:7197/healthz" { // spec 045: capture health; no answer here
				return "", os.ErrDeadlineExceeded
			}
			if url != "http://127.0.0.1:7197/metrics" {
				t.Fatalf("fetched %s", url)
			}
			// As the Prometheus text format writes it: shortest exact form, e.g. 1.79518514687e+09.
			start := strconv.FormatFloat(float64(now.Add(-sinceStart).Unix())+0.25, 'e', -1, 64)
			return "# HELP x\ngo_goroutines 9\nprocess_start_time_seconds " + start + "\n", nil
		}
		return results(f)["listener-ui"]
	}
	if r := setup(12*time.Second, true); r.Level != Warn || !strings.Contains(r.Detail, "warming up, about 12 s since the gateway started") || !strings.Contains(r.Fix, "may still be starting") {
		t.Fatalf("12 s: %+v", r)
	}
	lacksUIWarmupClaim(t, setup(12*time.Second, true))
	if r := setup(5*time.Minute, true); r.Level != Fail || !strings.Contains(r.Detail, "300 s after the gateway started") {
		t.Fatalf("5 min: %+v", r)
	}
	lacksUIWarmupClaim(t, setup(5*time.Minute, true))
	if r := setup(12*time.Second, false); r.Level != Fail || r.Detail != "127.0.0.1:7199 does not answer" {
		t.Fatalf("API down: %+v", r)
	}
	lacksUIWarmupClaim(t, setup(12*time.Second, false))
}

// Spec 025 AC5: a gateway failing its start under the service records the error;
// doctor names it while the record is fresh and the API is down, and not otherwise.
func TestDoctorServiceRestartingAfterStartupError(t *testing.T) {
	now := time.Unix(1_795_185_000, 0)
	setup := func(age time.Duration, apiUp bool) Result {
		f := installed(t)
		f.env.Now = func() time.Time { return now }
		f.env.HTTPStatus = func(url string) (int, error) {
			if !apiUp {
				return 0, os.ErrDeadlineExceeded
			}
			return 200, nil
		}
		rec, _ := json.Marshal(startup.Record{Error: "invalid config (key=listen_addr, reason=invalid address)",
			Key: "k", LoggedAt: now.Add(-age), FailedAt: now.Add(-age)})
		f.write(".local/state/llm-gateway/startup-error.json", string(rec))
		return results(f)["service"]
	}
	r := setup(4*time.Second, false)
	if r.Level != Fail || r.Detail != "service is restarting after a startup error: invalid config (key=listen_addr, reason=invalid address)" ||
		!strings.Contains(r.Fix, "journalctl --user -u llm-gateway.service -f") || !strings.Contains(r.Fix, "every 10 s") {
		t.Fatalf("fresh record, API down: %+v", r)
	}
	if r := setup(4*time.Second, true); r.Level != Pass {
		t.Fatalf("fresh record, API up (started since): %+v", r)
	}
	if r := setup(5*time.Minute, false); strings.Contains(r.Detail, "startup error") {
		t.Fatalf("old record: %+v", r)
	}
}

// Spec 051 AC20, E14, E15: doctor counts the runs that missed the gateway. With the gateway
// up it counts only those since its start; with it down it counts every line and says so.
// An install with no record path (from before 051) shows no check at all.
func TestDoctorUncapturedRuns(t *testing.T) {
	f := installed(t)
	p := f.paths()
	if p.Uncaptured == "" {
		t.Fatal("the fake home gives no record path")
	}
	if r, ok := results(f)["uncaptured"]; !ok || r.Level != Pass || !strings.HasPrefix(r.Detail, "0 runs missed the gateway") {
		t.Fatalf("no file yet: %+v (present %v)", r, ok)
	}

	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	before, after := start.Add(-time.Hour).Unix(), start.Add(time.Minute).Unix()
	if err := os.MkdirAll(filepath.Dir(p.Uncaptured), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Uncaptured, []byte(fmt.Sprintf("%d\n%d\n%d\n", before, after, after+5)), 0o600); err != nil {
		t.Fatal(err)
	}

	// gateway up: only the two runs after its start count (AC20)
	healthzFake(f, `{"status":"ok","since":"`+start.Format(time.RFC3339)+`","lost":0,"counts":{}}`)
	r := results(f)["uncaptured"]
	if r.Level != Warn || !strings.HasPrefix(r.Detail, "2 runs missed the gateway since the gateway started at 2026-12-01T09:00:00Z") || r.Fix == "" {
		t.Errorf("gateway up: %+v", r)
	}

	// gateway down: every line counts, and the detail says why (E15)
	f.env.Fetch = func(string) (string, error) { return "", os.ErrDeadlineExceeded }
	r = results(f)["uncaptured"]
	if r.Level != Warn || !strings.HasPrefix(r.Detail, "3 runs missed the gateway in total") {
		t.Errorf("gateway down: %+v", r)
	}

	// an install from before 051: no path in the state, so no check (E14)
	st, err := readState(p.State)
	if err != nil || st == nil || st.Uncaptured != p.Uncaptured {
		t.Fatalf("state: %+v %v", st, err)
	}
	st.Uncaptured = ""
	data, _ := json.Marshal(st)
	if err := os.WriteFile(p.State, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if r, ok := results(f)["uncaptured"]; ok {
		t.Errorf("an old install shows the check: %+v", r)
	}
}

// Spec 058 AC7: the fix for "gateway on PATH" names a step that works on Linux: add the
// folder, or run the installed binary's install, then open a new terminal.
func TestDoctorBinaryFixNamesInstall(t *testing.T) {
	f := installed(t)
	f.path["gateway"] = false
	r := results(f)["binary"]
	want := "add ~/.local/bin to PATH, or run ~/.local/bin/gateway install (it adds the line to your shell's startup file), then open a new terminal"
	if r.Fix != want {
		t.Fatalf("fix %q, want %q", r.Fix, want)
	}
	if strings.Contains(r.Fix, "install.sh") {
		t.Fatalf("fix still names install.sh: %q", r.Fix)
	}
}
