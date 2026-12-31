package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// hookServer stands in for the gateway: it proves its identity with token and keeps what is
// posted to it.
type hookServer struct {
	url, tokenFile string
	requests       atomic.Int64

	mu     sync.Mutex
	posts  [][]byte
	source []string
}

// startHookServer serves identity with the token in a new token file, or with another one
// when wrong, and holds every answer to a post (or to everything) for hang.
func startHookServer(t *testing.T, wrong bool, hangIdentity, hangPost bool) *hookServer {
	t.Helper()
	s := &hookServer{tokenFile: filepath.Join(t.TempDir(), "state", "gateway-token")}
	tok, err := identity.NewToken(s.tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if wrong {
		tok = bytes.Repeat([]byte("x"), identity.TokenSize)
	}
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(nil)
	r := chi.NewRouter()
	identity.Mount(tok, srv.Listener.Addr().String())(r)
	r.Post("/_gateway/hooks/claude-code", func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		s.mu.Lock()
		s.posts = append(s.posts, body)
		s.source = append(s.source, req.Header.Get("X-Llm-Gateway-Session-Source"))
		s.mu.Unlock()
		if hangPost {
			<-release
		}
	})
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s.requests.Add(1)
		if hangIdentity {
			<-release
		}
		r.ServeHTTP(w, req)
	})
	srv.Start()
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs first
	s.url = srv.URL
	return s
}

func (s *hookServer) args() []string {
	return []string{"-url", s.url, "-token-file", s.tokenFile}
}

func (s *hookServer) got() ([][]byte, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posts, s.source
}

var appEnv = map[string]string{"CLAUDE_CODE_ENTRYPOINT": "claude-desktop"}

// appHook runs the command and asserts what every run must do: exit 0, say nothing, end in
// time. It returns how long it took.
func appHook(t *testing.T, env map[string]string, stdin io.Reader, args ...string) time.Duration {
	t.Helper()
	var out, errb syncBuffer
	start := time.Now()
	code := run(t.Context(), deps{args: append([]string{"app-hook"}, args...), stdin: stdin, stdout: &out, stderr: &errb,
		lookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	took := time.Since(start)
	if code != exitOK || out.String() != "" || errb.String() != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	if took >= time.Second {
		t.Errorf("took %v", took)
	}
	return took
}

const event = "{\"hook_event_name\":\"Stop\",  \"session_id\":\"s1\",\n\"x\":\"\\u00e9 é\"}\n"

// Spec 076 AC1: the event arrives byte for byte, marked as from the app.
func TestAppHook_Delivers(t *testing.T) {
	s := startHookServer(t, false, false, false)
	appHook(t, appEnv, strings.NewReader(event), s.args()...)
	posts, source := s.got()
	if len(posts) != 1 || string(posts[0]) != event || source[0] != "app" {
		t.Fatalf("posts %q, source %v", posts, source)
	}
}

// With no -token-file it is the gateway's own path.
func TestAppHook_DefaultTokenFile(t *testing.T) {
	s := startHookServer(t, false, false, false)
	state := filepath.Dir(filepath.Dir(s.tokenFile))
	if err := os.Rename(filepath.Dir(s.tokenFile), filepath.Join(state, "llm-gateway")); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CLAUDE_CODE_ENTRYPOINT": "claude-desktop", "XDG_STATE_HOME": state}
	appHook(t, env, strings.NewReader(event), "-url", s.url)
	if posts, _ := s.got(); len(posts) != 1 {
		t.Fatalf("posts %q", posts)
	}
}

// Spec 076 AC2: another entrypoint, or model calls that already go to this gateway, do
// nothing: not one request.
func TestAppHook_NotWanted(t *testing.T) {
	s := startHookServer(t, false, false, false)
	port := s.url[strings.LastIndex(s.url, ":")+1:]
	for name, env := range map[string]map[string]string{
		"terminal":      {"CLAUDE_CODE_ENTRYPOINT": "cli"},
		"no entrypoint": {},
		"base url": {"CLAUDE_CODE_ENTRYPOINT": "claude-desktop",
			"ANTHROPIC_BASE_URL": "http://localhost:" + port + "/anthropic"},
		"ipv6 base url": {"CLAUDE_CODE_ENTRYPOINT": "claude-desktop", "ANTHROPIC_BASE_URL": "http://[::1]:" + port},
	} {
		t.Run(name, func(t *testing.T) {
			appHook(t, env, strings.NewReader(event), s.args()...)
			if n := s.requests.Load(); n != 0 {
				t.Fatalf("%d requests", n)
			}
		})
	}
}

func TestAppHook_WrongIdentity(t *testing.T) {
	s := startHookServer(t, true, false, false)
	appHook(t, appEnv, strings.NewReader(event), s.args()...)
	if posts, _ := s.got(); len(posts) != 0 {
		t.Fatalf("posted to a stranger: %q", posts)
	}
}

func TestAppHook_GatewayDownOrHanging(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	down := "http://" + ln.Addr().String()
	_ = ln.Close()
	s := startHookServer(t, false, false, false)
	appHook(t, appEnv, strings.NewReader(event), "-url", down, "-token-file", s.tokenFile)
	appHook(t, appEnv, strings.NewReader(event), "-url", s.url, "-token-file", s.tokenFile+".gone")

	for name, hang := range map[string]*hookServer{
		"identity": startHookServer(t, false, true, false),
		"post":     startHookServer(t, false, false, true),
	} {
		t.Run(name, func(t *testing.T) {
			appHook(t, appEnv, strings.NewReader(event), hang.args()...)
		})
	}
}

// An input that never ends does not hold the hook, whether it is wanted or not.
func TestAppHook_EndlessStdin(t *testing.T) {
	s := startHookServer(t, false, false, false)
	for _, env := range []map[string]string{appEnv, {}} {
		r, w := io.Pipe()
		t.Cleanup(func() { _ = w.Close() })
		appHook(t, env, r, s.args()...)
	}
	if n := s.requests.Load(); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestAppHook_Oversized(t *testing.T) {
	s := startHookServer(t, false, false, false)
	appHook(t, appEnv, io.LimitReader(zeros{}, appHookMaxBody+1), s.args()...)
	appHook(t, appEnv, strings.NewReader(""), s.args()...)
	appHook(t, appEnv, nil, s.args()...)
	if n := s.requests.Load(); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestAppHook_BadArgs(t *testing.T) {
	for _, args := range [][]string{{"-bogus"}, {"-url"}, {"word"}, {"-token-file", "rel"}, {"-url", "://"}, {"-url", ""}} {
		appHook(t, appEnv, strings.NewReader(event), args...)
	}
}

func TestAppHook_Help(t *testing.T) {
	var out bytes.Buffer
	code := run(t.Context(), deps{args: []string{"app-hook", "--help"}, stdout: &out,
		lookupEnv: func(string) (string, bool) { return "", false }})
	if code != exitOK || !strings.Contains(out.String(), "Usage: gateway app-hook") {
		t.Fatalf("%d %q", code, out.String())
	}
}

// The last guard: if anything holds the command past its time, the process is ended.
func TestAppHook_HardStop(t *testing.T) {
	exited := make(chan int, 1)
	old := appHookExit
	appHookExit = func(code int) { exited <- code }
	t.Cleanup(func() { appHookExit = old })
	var code int
	run(t.Context(), deps{args: []string{"app-hook"}, lookupEnv: func(string) (string, bool) {
		select {
		case code = <-exited:
		case <-time.After(5 * time.Second):
			t.Error("never ended")
			code = -1
		}
		return "", false
	}})
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
}

// The built binary, as a hook runs it: a real process, its real output and exit code.
func TestAppHook_Binary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "gateway")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = buildEnv()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	s := startHookServer(t, false, false, false)
	hang := startHookServer(t, false, true, false)
	runBinary(t, bin, "claude-desktop", s.args())
	if posts, _ := s.got(); len(posts) != 1 || string(posts[0]) != event {
		t.Fatalf("delivers: %q", posts)
	}
	runBinary(t, bin, "cli", s.args())
	runBinary(t, bin, "claude-desktop", []string{"-bogus"})
	runBinary(t, bin, "claude-desktop", hang.args())
	if posts, _ := s.got(); len(posts) != 1 {
		t.Fatalf("%d posts", len(posts))
	}
}

func runBinary(t *testing.T, bin, entry string, args []string) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"app-hook"}, args...)...)
	cmd.Env = append(gatewayFreeEnv(), "CLAUDE_CODE_ENTRYPOINT="+entry, "ANTHROPIC_BASE_URL=")
	cmd.Stdin = strings.NewReader(event)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	if err := cmd.Run(); err != nil || out.Len() > 0 || errb.Len() > 0 {
		t.Fatalf("%v: %v, stdout %q, stderr %q", args, err, out.String(), errb.String())
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("%v took %v", args, took)
	}
}
