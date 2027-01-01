package main

import (
	"database/sql"
	"encoding/json"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// keepRun runs `gateway keep-days args...` with env, stdin as given and a terminal or not.
func keepRun(t *testing.T, env map[string]string, stdin io.Reader, terminal bool, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut syncBuffer
	code = run(t.Context(), deps{
		args:       append([]string{"keep-days"}, args...),
		lookupEnv:  func(name string) (string, bool) { v, ok := env[name]; return v, ok },
		stdout:     &out,
		stderr:     &errOut,
		stdin:      stdin,
		isTerminal: func(io.Reader) bool { return terminal },
	})
	return code, out.String(), errOut.String()
}

// keepJSONOf decodes the one document of a --json run.
func keepJSONOf(t *testing.T, stdout string) keepDoc {
	t.Helper()
	var doc keepDoc
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%v: %q", err, stdout)
	}
	if doc.Format != "llm-gateway.keep-days" || doc.Version != 1 || dec.More() {
		t.Fatalf("not one keep-days document: %q", stdout)
	}
	return doc
}

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// keepStore is a seeded store and a config file over it, with no gateway running.
func keepStore(t *testing.T, extra string) (store, path, text string) {
	t.Helper()
	store, path = t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, store)
	text = "listen_addr: " + freeAddr(t) + "\ncapture:\n  dir: " + store + "\n" + extra
	keepConfig(t, path, text)
	return store, path, text
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// AC18: show, with the gateway stopped: the number, its source, the file and the next
// cleanup; the installed config is found through HOME.
func TestKeepDays_Show(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	code, out, errOut := keepRun(t, env, nil, false, "--json")
	if doc := keepJSONOf(t, out); code != exitOK || doc.Days != 0 || doc.Source != "not_set" || doc.File != "" {
		t.Fatalf("%d %+v %s", code, doc, errOut)
	}
	path := filepath.Join(home, ".config", "llm-gateway", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	keepConfig(t, path, "listen_addr: "+freeAddr(t)+"\ncapture:\n  keep_days: 30\n")
	code, out, errOut = keepRun(t, env, nil, false)
	for _, want := range []string{"Keep data:    30 days", "Source:       the config file", "Config file:  " + path,
		"Next cleanup: a minute after the gateway starts"} {
		if !strings.Contains(out, want) {
			t.Errorf("%d: lacks %q:\n%s%s", code, want, out, errOut)
		}
	}
	// ./config.yaml wins over the installed one, -config over both.
	keepConfig(t, "config.yaml", "listen_addr: "+freeAddr(t)+"\n")
	if _, out, _ = keepRun(t, env, nil, false, "--json"); keepJSONOf(t, out).Source != "not_set" {
		t.Errorf("./config.yaml not used: %s", out)
	}
	if _, out, _ = keepRun(t, env, nil, false, "-config", path, "--json"); keepJSONOf(t, out).Days != 30 {
		t.Errorf("-config not used: %s", out)
	}
}

// AC19, R3: a number that would delete asks; no terminal and --json need --yes; --dry-run
// changes nothing; a no saves nothing. The command itself never deletes.
func TestKeepDays_SetAsksAndNeverDeletes(t *testing.T) {
	dir, path, text := keepStore(t, "")
	unchanged := func(step string) {
		t.Helper()
		if got := fileText(t, path); got != text {
			t.Fatalf("%s: config changed:\n%s", step, got)
		}
		if n := countExchanges(t, dir); n != 5 {
			t.Fatalf("%s: exchanges = %d", step, n)
		}
	}

	code, out, errOut := keepRun(t, nil, strings.NewReader("y\n"), false, "30", "-config", path)
	if code != exitConfig || !strings.Contains(errOut, "stdin is not a terminal") || !strings.Contains(out, "sessions     1") {
		t.Fatalf("no terminal: %d %q %q", code, out, errOut)
	}
	unchanged("no terminal")

	code, out, _ = keepRun(t, nil, nil, true, "-config", path, "--json", "30")
	if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "confirmation_required" ||
		doc.Plan == nil || doc.Plan.Sessions != 1 || doc.Plan.Calls != 3 || doc.Saved || doc.Days != 0 {
		t.Fatalf("--json: %d %s", code, out)
	}
	unchanged("--json")

	code, out, _ = keepRun(t, nil, nil, false, "-config", path, "30", "--dry-run", "--json")
	if doc := keepJSONOf(t, out); code != exitOK || !doc.DryRun || doc.Saved || doc.Plan == nil || doc.Plan.Calls != 3 ||
		doc.Requested == nil || *doc.Requested != 30 {
		t.Fatalf("--dry-run: %d %s", code, out)
	}
	code, out, _ = keepRun(t, nil, nil, false, "--dry-run", "-config", path, "30")
	if code != exitOK || !strings.Contains(out, "This would delete") || !strings.Contains(out, "dry run: nothing was changed") {
		t.Fatalf("--dry-run text: %d %s", code, out)
	}
	unchanged("--dry-run")

	code, out, _ = keepRun(t, nil, strings.NewReader("n\n"), true, "-config", path, "30")
	if code != exitOK || !strings.Contains(out, "Save this number? [y/N]") || !strings.Contains(out, "nothing saved") {
		t.Fatalf("no: %d %s", code, out)
	}
	unchanged("no")

	code, out, errOut = keepRun(t, nil, strings.NewReader("y\n"), true, "-config", path, "30")
	for _, want := range []string{"Config file: " + path, "Saved: data is kept for 30 days.",
		"deleted for good at the next daily cleanup: a minute after the gateway starts."} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Fatalf("yes: %d lacks %q: %q %q", code, want, out, errOut)
		}
	}
	if got := fileText(t, path); !strings.Contains(got, "keep_days: 30") {
		t.Fatalf("not saved:\n%s", got)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Fatalf("the command deleted: %d", n)
	}
}

// A number that deletes nothing needs no --yes, and forever never opens the store.
func TestKeepDays_NothingToDelete(t *testing.T) {
	dir, path, _ := keepStore(t, "")
	code, out, errOut := keepRun(t, nil, nil, false, "-config", path, "--json", "3650")
	if doc := keepJSONOf(t, out); code != exitOK || !doc.Saved || doc.Days != 3650 || doc.Source != "file" {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if err := os.WriteFile(filepath.Join(dir, "gateway.db"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := fileText(t, path)
	code, out, _ = keepRun(t, nil, nil, false, "-config", path, "--json", "30", "--yes")
	if doc := keepJSONOf(t, out); code != exitRuntime || doc.Saved || doc.Error == nil || doc.Error.Code != "store_unreadable" {
		t.Fatalf("broken store: %d %s", code, out)
	}
	if fileText(t, path) != before {
		t.Fatal("saved over a store that cannot be planned")
	}
	code, out, errOut = keepRun(t, nil, nil, false, "-config", path, "forever")
	if code != exitOK || !strings.Contains(out, "data is kept forever") || !strings.Contains(fileText(t, path), "# keep_days: 3650") {
		t.Fatalf("forever: %d %s %s", code, out, errOut)
	}

	// A store that is not there may be on a disk that is not connected: no number is saved
	// unseen, and none is made.
	empty := filepath.Join(t.TempDir(), "none")
	text := "listen_addr: " + freeAddr(t) + "\ncapture:\n  dir: " + empty + "\n"
	keepConfig(t, path, text)
	for _, make := range []bool{false, true} { // no folder, then an empty mount point
		if make {
			if err := os.Mkdir(empty, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		code, out, _ = keepRun(t, nil, nil, false, "-config", path, "30", "--yes", "--json")
		if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "store_unknown" || fileText(t, path) != text {
			t.Fatalf("no store: %d %s", code, out)
		}
	}
	if left, err := os.ReadDir(empty); err != nil || len(left) != 0 {
		t.Fatalf("a store was made: %v, %v", left, err)
	}
}

// AC20: every refusal is one document with a stable code.
func TestKeepDays_Refusals(t *testing.T) {
	t.Chdir(t.TempDir())
	_, path, text := keepStore(t, "")
	flow := filepath.Join(t.TempDir(), "flow.yaml")
	keepConfig(t, flow, "capture: {workers: 1}\n")
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	keepConfig(t, bad, "capture:\n  keep_days: 0\n")
	for _, c := range []struct {
		name string
		env  map[string]string
		args []string
		code string
		exit int
	}{
		{"bad number", nil, []string{"-config", path, "0"}, "usage", exitConfig},
		{"two numbers", nil, []string{"-config", path, "1", "2"}, "usage", exitConfig},
		{"bad flag", nil, []string{"--older"}, "usage", exitConfig},
		{"bad config", nil, []string{"-config", bad, "30"}, "config", exitConfig},
		{"no config", nil, []string{"30", "--yes"}, "no_config_file", exitConfig},
		{"environment", map[string]string{"GATEWAY_CAPTURE_KEEP_DAYS": "7"}, []string{"-config", path, "30", "--yes"}, "environment_set", exitConfig},
		{"flow style", nil, []string{"-config", flow, "30", "--yes"}, "config_not_editable", exitConfig},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := keepRun(t, c.env, nil, false, append(c.args, "--json")...)
			doc := keepJSONOf(t, out)
			if code != c.exit || doc.Error == nil || doc.Error.Code != c.code || doc.Saved {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			if c.code == "config_not_editable" && !strings.Contains(doc.Error.Message, "keep_days: 30") {
				t.Errorf("no line to add by hand: %s", doc.Error.Message)
			}
		})
	}
	if fileText(t, path) != text {
		t.Error("config changed")
	}
	// The variable's number is shown, with its source.
	_, out, _ := keepRun(t, map[string]string{"GATEWAY_CAPTURE_KEEP_DAYS": "7"}, nil, false, "-config", path, "--json")
	if doc := keepJSONOf(t, out); doc.Days != 7 || doc.Source != "environment" {
		t.Errorf("%s", out)
	}
}

// changeOnRead runs change before the answer is read: another writer between the plan and
// the save.
type changeOnRead struct {
	io.Reader
	change func()
}

func (r changeOnRead) Read(p []byte) (int, error) {
	r.change()
	return r.Reader.Read(p)
}

// AC14: two writers at once: the file changed while the question waited, so the second
// writes nothing.
func TestKeepDays_TwoWriters(t *testing.T) {
	_, path, _ := keepStore(t, "")
	stdin := changeOnRead{strings.NewReader("y\n"), func() {
		if code, out, errOut := keepRun(t, nil, nil, false, "-config", path, "90", "--yes"); code != exitOK {
			t.Errorf("first writer: %d %s %s", code, out, errOut)
		}
	}}
	code, _, errOut := keepRun(t, nil, stdin, true, "-config", path, "30")
	if code != exitRuntime || !strings.Contains(errOut, "changed since it was read") {
		t.Fatalf("%d %q", code, errOut)
	}
	if got := fileText(t, path); !strings.Contains(got, "keep_days: 90") || strings.Contains(got, "keep_days: 30") {
		t.Fatalf("the first writer's number is gone:\n%s", got)
	}
}

// R4, AC9, AC16: the command writes, the running gateway takes it up, and the command,
// /healthz and GET /api/keep-days agree. The command starts no cleanup of its own.
func TestKeepDaysLive_SameNumberEverywhere(t *testing.T) {
	fastSchedule(t, time.Hour, time.Hour)
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	api := freeAddr(t)
	keepConfig(t, path, "listen_addr: "+api+"\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  workers: 1\n  dir: "+dir+"\n")
	g := startGateway(t, options{args: []string{"-config", path}, realListen: true,
		env: map[string]string{"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": jsonUpstream(t).URL, "GATEWAY_LOG_LEVEL": "debug"}})
	g.waitLine("gateway started")
	ui := uiAddr(g)

	code, out, errOut := keepRun(t, nil, nil, false, "-config", path, "30", "--yes", "--json")
	doc := keepJSONOf(t, out)
	if code != exitOK || !doc.Saved || !doc.Running || doc.Days != 30 || doc.GatewayDays == nil || *doc.GatewayDays != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	// The file has rested in the eyes of the gateway only later: give it that age.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	g.waitLine("capture.keep_days changed in the config file: the next cleanup deletes more")

	get := func(url string, into any) {
		t.Helper()
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
			t.Fatal(err)
		}
	}
	var health struct {
		Keep struct {
			Days   int    `json:"days"`
			Source string `json:"source"`
		} `json:"keep"`
		Convert *observability.Convert `json:"convert"`
	}
	get("http://"+api+"/healthz", &health)
	// 078: /healthz also says which store is made smaller, for `gateway storage` and doctor.
	if health.Convert == nil || health.Convert.Store != keepdays.PathID(dir) {
		t.Errorf("health convert = %+v", health.Convert)
	}
	var page struct {
		Days   int    `json:"days"`
		Source string `json:"source"`
	}
	get("http://"+ui+"/api/keep-days", &page)
	_, out, _ = keepRun(t, nil, nil, false, "-config", path, "--json")
	shown := keepJSONOf(t, out)
	if health.Keep.Days != 30 || page.Days != 30 || shown.Days != 30 || shown.GatewayDays != nil || !shown.Running ||
		health.Keep.Source != "file" || page.Source != "file" || shown.Source != "file" || shown.NextCleanup == nil {
		t.Errorf("health %+v, page %+v, command %s", health.Keep, page, out)
	}
	g.stop()
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// E1: only the running gateway has the variable set: the command says so and writes nothing.
func TestKeepDaysLive_GatewayEnvironmentWins(t *testing.T) {
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	api := freeAddr(t)
	text := "listen_addr: " + api + "\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  dir: " + dir + "\n"
	keepConfig(t, path, text)
	g := startGateway(t, options{args: []string{"-config", path}, realListen: true,
		env: map[string]string{"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": jsonUpstream(t).URL, "GATEWAY_CAPTURE_KEEP_DAYS": "7"}})
	g.waitLine("gateway started")
	code, out, _ := keepRun(t, nil, nil, false, "-config", path, "30", "--yes", "--json")
	if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "environment_set" || doc.Days != 7 {
		t.Fatalf("%d %s", code, out)
	}
	if fileText(t, path) != text {
		t.Error("config changed")
	}
	g.stop()
}

// R3: the command counts on the store the gateway cleans, or saves no number of days. The
// store of a running gateway decides; without one the file must name it. Forever is always
// allowed: it deletes nothing.
func TestKeepDays_AnotherStore(t *testing.T) {
	refused := func(name string, env map[string]string, path string) {
		t.Helper()
		before := fileText(t, path)
		code, out, _ := keepRun(t, env, nil, false, "-config", path, "30", "--yes", "--json")
		if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "store_unknown" || doc.Saved {
			t.Errorf("%s: %d %s", name, code, out)
		}
		if fileText(t, path) != before {
			t.Errorf("%s: config changed", name)
		}
		if code, out, errOut := keepRun(t, env, nil, false, "-config", path, "forever"); code != exitOK {
			t.Errorf("%s: forever: %d %s %s", name, code, out, errOut)
		}
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	keepConfig(t, path, "listen_addr: "+freeAddr(t)+"\ncapture:\n  workers: 1\n")
	refused("unset", map[string]string{"XDG_DATA_HOME": t.TempDir()}, path)
	_, named, _ := keepStore(t, "")
	refused("this shell's variable", map[string]string{"GATEWAY_CAPTURE_DIR": t.TempDir()}, named)

	// A running gateway whose own environment names another store.
	keepConfig(t, path, "listen_addr: "+freeAddr(t)+"\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  dir: "+t.TempDir()+"\n")
	real := t.TempDir()
	seedPrune(t, real)
	g := startGateway(t, options{args: []string{"-config", path}, realListen: true,
		env: map[string]string{"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": jsonUpstream(t).URL, "GATEWAY_CAPTURE_DIR": real}})
	defer g.stop()
	g.waitLine("gateway started")
	refused("the gateway's variable", nil, path)
	// Told the same store, it counts there.
	code, out, _ := keepRun(t, map[string]string{"GATEWAY_CAPTURE_DIR": real}, nil, false, "-config", path, "30", "--dry-run", "--json")
	if doc := keepJSONOf(t, out); code != exitOK || doc.Plan == nil || doc.Plan.Sessions != 1 {
		t.Errorf("the same store: %d %s", code, out)
	}
}

// The preview never migrates the store: an older gateway may still be running on it.
func TestKeepDays_LeavesAnOlderStore(t *testing.T) {
	dir, path, _ := keepStore(t, "")
	version := func(set string) (n int) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(dir, "gateway.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if set != "" {
			if _, err := db.Exec(set); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	version("PRAGMA user_version = 8")
	code, out, _ := keepRun(t, nil, nil, false, "-config", path, "30", "--dry-run", "--json")
	if doc := keepJSONOf(t, out); code != exitRuntime || doc.Error == nil || doc.Error.Code != "store_unreadable" {
		t.Errorf("%d %s", code, out)
	}
	if n := version(""); n != 8 {
		t.Errorf("the store went to schema %d", n)
	}
}

// R4: a file the running gateway does not read is never changed as if it did, forever
// included; showing it says so.
func TestKeepDaysLive_AnotherConfigFile(t *testing.T) {
	dir, theirs := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	text := "listen_addr: " + freeAddr(t) + "\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  dir: " + dir + "\n  keep_days: 30\n"
	keepConfig(t, theirs, text)
	g := startGateway(t, options{args: []string{"-config", theirs}, realListen: true,
		env: map[string]string{"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": jsonUpstream(t).URL}})
	defer g.stop()
	g.waitLine("gateway started")
	t.Chdir(t.TempDir()) // a folder with a valid config.yaml of its own, as a checkout has
	keepConfig(t, "config.yaml", text)
	for _, days := range []string{"forever", "3650"} {
		code, out, _ := keepRun(t, nil, nil, false, days, "--yes", "--json")
		if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "other_config" || doc.Saved ||
			doc.Follows == nil || *doc.Follows {
			t.Errorf("%s: %d %s", days, code, out)
		}
	}
	if fileText(t, "config.yaml") != text || fileText(t, theirs) != text {
		t.Error("a config changed")
	}
	// Through a symlink it is the same file, and this shell's variable is not the gateway's.
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(theirs, link); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"GATEWAY_CAPTURE_KEEP_DAYS": "90"}
	_, out, _ := keepRun(t, env, nil, false, "-config", link, "--json")
	if doc := keepJSONOf(t, out); doc.Days != 30 || doc.Source != "file" || doc.Follows == nil || !*doc.Follows {
		t.Errorf("show: %s", out)
	}
	if code, out, errOut := keepRun(t, env, nil, false, "-config", link, "forever"); code != exitOK || !strings.Contains(fileText(t, theirs), "# keep_days: 30") {
		t.Errorf("through the link: %d %s %s", code, out, errOut)
	}
}

// The store /healthz names is the one the gateway has open, also when the path leads
// somewhere else later.
func TestKeepDaysLive_StoreMovedAway(t *testing.T) {
	old, link, path := t.TempDir(), filepath.Join(t.TempDir(), "data"), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, old)
	if err := os.Symlink(old, link); err != nil {
		t.Fatal(err)
	}
	keepConfig(t, path, "listen_addr: "+freeAddr(t)+"\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  dir: "+link+"\n")
	g := startGateway(t, options{args: []string{"-config", path}, realListen: true,
		env: map[string]string{"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": jsonUpstream(t).URL}})
	defer g.stop()
	g.waitLine("gateway started")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	code, out, _ := keepRun(t, nil, nil, false, "-config", path, "30", "--yes", "--json")
	if doc := keepJSONOf(t, out); code != exitConfig || doc.Error == nil || doc.Error.Code != "store_unknown" {
		t.Errorf("%d %s", code, out)
	}
}

// A number at the very end of the file does not count, and the command says so; saving it
// ends the line.
func TestKeepDays_CutOffNumber(t *testing.T) {
	_, path, text := keepStore(t, "")
	keepConfig(t, path, text+"  keep_days: 3")
	_, out, _ := keepRun(t, nil, nil, false, "-config", path, "--json")
	if doc := keepJSONOf(t, out); doc.Days != 0 || doc.Problem == "" {
		t.Errorf("%s", out)
	}
	if code, out, errOut := keepRun(t, nil, nil, false, "-config", path, "3650"); code != exitOK || fileText(t, path) != text+"  keep_days: 3650\n" {
		t.Errorf("%d %s %s: %q", code, out, errOut, fileText(t, path))
	}
}
