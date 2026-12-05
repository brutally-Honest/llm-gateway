package install

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/server"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// A bind that fails for a reason other than a busy port (the address is not on this
// machine) keeps the port blocking, says so, and is not an unknown holder or the gateway.
func TestProbePortBindErrorIsNotUnknownHolder(t *testing.T) {
	f := newFake(t, "linux")
	free, holder := probePort(f.env, "203.0.113.1", 7298)
	if free {
		t.Fatal("an address not on this machine reported free")
	}
	if !strings.HasPrefix(holder, "cannot bind 203.0.113.1: ") {
		t.Errorf("holder = %q", holder)
	}
	if isUnknownHolder(holder) || isGatewayHolder(holder) {
		t.Errorf("holder %q taken for unknown or the gateway", holder)
	}
}

// /dev/null is a character device but no terminal: questions read from it would only
// see end of file, so the installer must say there is no terminal instead (D14; found
// on the real-machine check, where the Bash tool's stdin is /dev/null).
func TestIsTerminalExcludesDevNull(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	if isTerminal(null) {
		t.Fatal("/dev/null taken for a terminal")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "answers"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if isTerminal(file) || isTerminal(strings.NewReader("y\n")) {
		t.Fatal("a file or a reader taken for a terminal")
	}
}

// B13 (spec 024 AC9): with neither lsof nor ss to ask, a busy port's owner is unknown,
// never "another process", which made the running gateway's own ports read as foreign.
func TestPortHolderUnknownWithoutTools(t *testing.T) {
	r := &fakeRunner{}
	e := &Env{GOOS: "darwin", Run: r, LookPath: func(string) (string, error) { return "", os.ErrNotExist }}
	if got := portHolder(e, 7197); !strings.Contains(got, "unknown") || !strings.Contains(got, "lsof") {
		t.Fatalf("holder = %q, want an unknown owner naming the missing lsof", got)
	}
	if len(r.outputs) != 0 {
		t.Fatalf("ran %v with no tool on PATH", r.outputs)
	}
	e.GOOS = "linux"
	if got := portHolder(e, 7197); !strings.Contains(got, "unknown") || !strings.Contains(got, "ss") {
		t.Fatalf("linux holder = %q, want an unknown owner naming the missing ss", got)
	}
}

// B13: preflight never names "another process"; a port whose owner was not found reads
// as held by an unknown process.
func TestPortsUnknownHolderWording(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = ""
	f.install(InstallOptions{Check: true})
	contains(t, f.out.String(), "7197 held by an unknown process")
	lacks(t, f.out.String(), "another process")
}

// ownGatewayFake is a linux install fake with no lsof or ss on PATH and ports 7195,
// 7197, 7198 and 7199 busy, their owner asked of the real portHolder. healthz and uiHealth
// are the bodies the API and UI health routes give, "" for no answer.
func ownGatewayFake(t *testing.T, healthz, uiHealth string) *fake {
	t.Helper()
	f := newFake(t, "linux")
	delete(f.path, "lsof")
	delete(f.path, "ss")
	for _, port := range []int{7195, 7197, 7198, 7199} {
		f.busy[port] = portHolder(f.env, port)
	}
	f.env.Fetch = func(url string) (string, error) {
		switch url {
		case "http://127.0.0.1:7197/healthz":
			if healthz != "" {
				return healthz, nil
			}
		case "http://127.0.0.1:7199/api/health":
			if uiHealth != "" {
				return uiHealth, nil
			}
		}
		return "", os.ErrDeadlineExceeded
	}
	return f
}

// realAPIBody is what GET /healthz answers for health (nil: the server's own, all ok), taken
// from the server's real router, so a fake cannot drift from the handler it stands for.
func realAPIBody(t *testing.T, health func() observability.Health) string {
	t.Helper()
	s := server.NewWithHealth(zap.NewNop(), nil, health)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	return getBody(t, "http://"+ln.Addr().String()+"/healthz")
}

// realUIBody is what GET /api/health answers for health, from the UI's real router.
func realUIBody(t *testing.T, health func() observability.Health) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: ui.Handler(ui.Deps{Addr: ln.Addr().String(), Log: zap.NewNop(), Health: health})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return getBody(t, "http://"+ln.Addr().String()+"/api/health")
}

func getBody(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, %v", url, resp.StatusCode, err)
	}
	return string(body)
}

// lostHealth is a capture health that has lost something: /healthz says degraded.
func lostHealth() observability.Health {
	return observability.HealthOf(observability.Loss{HookEventsDropped: 2}, time.Now())
}

// Spec 052 AC9 (#12): with neither lsof nor ss, the gateway holding its own API port is
// recognised from the real /healthz body, which has more fields than {"status":"ok"}.
func TestPortsOwnGatewayRecognisedFromRealBodyWithoutTools(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "lsof")
	delete(f.path, "ss")
	f.busy[7197] = portHolder(f.env, 7197)
	f.env.Fetch = func(url string) (string, error) {
		if url == "http://127.0.0.1:7197/healthz" {
			return realAPIBody(t, nil), nil
		}
		return "", os.ErrDeadlineExceeded
	}
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d, want the gateway recognised\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7197 held by the running gateway")
	lacks(t, f.out.String(), "unknown process")
}

// Spec 052 #12: a degraded gateway is still this gateway. Its /healthz answers status
// "degraded" with the same shape, and preflight must not call it a stranger.
func TestPortsOwnGatewayDegradedStillRecognised(t *testing.T) {
	f := ownGatewayFake(t, realAPIBody(t, lostHealth), "")
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "held by the running gateway")
	lacks(t, f.out.String(), "unknown process")
}

// Spec 025 AC3: with no tool to name a port's owner, ports held by a process that
// answers this gateway's health routes are the running gateway's, so a reinstall goes on
// and says how the gateway was found.
func TestPortsOwnGatewayFoundByHealth(t *testing.T) {
	f := ownGatewayFake(t, realAPIBody(t, nil), realUIBody(t, nil))
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7197, 7198, 7199 held by the running gateway")
	containsFlat(t, f.out.String(), "it answers its health routes")
	lacks(t, f.out.String(), "unknown process")
}

// Spec 025 AC3: a process that does not answer as this gateway (nothing, or another
// service's health body) keeps the ports busy with an unknown owner, and preflight fails.
func TestPortsUnknownProcessNotTakenForGateway(t *testing.T) {
	for name, bodies := range map[string][2]string{
		"no answer":     {"", ""},
		"other service": {`{"status":"healthy"}`, "ok"},
		"bare status":   {`{"status":"ok"}`, `{"ok":false}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := ownGatewayFake(t, bodies[0], bodies[1])
			if code := f.install(InstallOptions{Yes: true}); code == ExitOK {
				t.Fatalf("exit %d, want a preflight failure\n%s", code, f.out)
			}
			contains(t, f.out.String(), "7197 held by an unknown process")
			lacks(t, f.out.String(), "held by the running gateway")
		})
	}
}

// Spec 025 AC3, research D6: right after a restart the UI holds 7199 but does not answer
// while it warms up. The API answering is enough for all four of the gateway's ports, so
// a second reinstall soon after the first goes on. 7196 is not probed at all (spec 052 #6).
func TestPortsOwnGatewayWhileUIWarmsUp(t *testing.T) {
	f := ownGatewayFake(t, realAPIBody(t, nil), "")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if slices.Contains(f.probed, "127.0.0.1:7196") {
		t.Errorf("7196 was probed: %v", f.probed)
	}
	containsFlat(t, f.out.String(), "7195, 7197, 7198, 7199 held by the running gateway")
}
