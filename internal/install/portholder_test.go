package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// procProc is one process of a fake /proc tree: its comm ("" for none, so unreadable) and
// the socket inodes its fds point at.
type procProc struct {
	comm    string
	sockets []string
}

// fakeProc writes a /proc tree under a temp dir: net/tcp and net/tcp6 with the given
// entries (see tcpLine) and one dir per process with fd links.
func fakeProc(t *testing.T, tcp, tcp6 []string, procs map[int]procProc) string {
	t.Helper()
	root := t.TempDir()
	header := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("net/tcp", header+strings.Join(tcp, "\n")+"\n")
	write("net/tcp6", header+strings.Join(tcp6, "\n")+"\n")
	for pid, pr := range procs {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if pr.comm != "" {
			write(filepath.Join(strconv.Itoa(pid), "comm"), pr.comm+"\n")
		}
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/dev/null", filepath.Join(dir, "fd", "0")); err != nil {
			t.Fatal(err)
		}
		for i, ino := range pr.sockets {
			if err := os.Symlink("socket:["+ino+"]", filepath.Join(dir, "fd", strconv.Itoa(i+3))); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// tcpLine is a /proc/net/tcp row: the address as /proc writes it, the port in hex, the
// state ("0A" is LISTEN) and the socket inode.
func tcpLine(addr string, port int, state, inode string) string {
	return fmt.Sprintf("   0: %s:%04X %s:0000 %s 00000000:00000000 00:00000000 00000000  1000        0 %s 1 0000000000000000 100 0 0 10 0",
		addr, port, strings.Repeat("0", len(addr)), state, inode)
}

const (
	loop4 = "0100007F"                         // 127.0.0.1
	loop6 = "00000000000000000000000001000000" // ::1
	any4  = "00000000"                         // 0.0.0.0
	any6  = "00000000000000000000000000000000" // ::
)

func procEnv(t *testing.T, root string) *Env {
	t.Helper()
	f := newFake(t, "linux")
	f.env.ProcDir = root
	return f.env
}

// Spec 052 AC16: with no lsof and no ss, the owner of a port is found from /proc: the
// LISTEN socket's inode, then the process whose fd links to it.
func TestProcHolderFindsListenerByInode(t *testing.T) {
	root := fakeProc(t,
		[]string{tcpLine(loop4, 7197, "0A", "5001"), tcpLine(loop4, 7198, "0A", "5002")},
		[]string{tcpLine(loop6, 7300, "0A", "5003")},
		map[int]procProc{
			10:  {comm: "bash", sockets: []string{"9999"}},
			321: {comm: "nginx", sockets: []string{"5001"}},
			322: {comm: "python3", sockets: []string{"5003"}},
		})
	e := procEnv(t, root)
	if name, pid := procHolder(e, "127.0.0.1", 7197); name != "nginx (pid 321)" || pid != 321 {
		t.Errorf("ipv4 holder = %q, %d", name, pid)
	}
	if name, pid := procHolder(e, "::1", 7300); name != "python3 (pid 322)" || pid != 322 {
		t.Errorf("ipv6 holder = %q, %d", name, pid)
	}
	if name, pid := procHolder(e, "[::1]", 7300); name != "python3 (pid 322)" || pid != 322 {
		t.Errorf("bracketed ipv6 holder = %q, %d", name, pid)
	}
}

// A listener on another address of the same port, or one that is not LISTENing, is not
// the holder; a wildcard listener is, since it collides with any address of its port.
func TestProcHolderMatchesHostAndState(t *testing.T) {
	procs := map[int]procProc{
		50: {comm: "other", sockets: []string{"6001"}},
		51: {comm: "wild", sockets: []string{"6002"}},
		52: {comm: "wild6", sockets: []string{"6003"}},
		53: {comm: "closing", sockets: []string{"6004"}},
	}
	cases := []struct {
		name      string
		tcp, tcp6 []string
		host      string
		want      int
	}{
		{"other v4 address", []string{tcpLine("0200007F", 7197, "0A", "6001")}, nil, "127.0.0.1", 0},
		{"wrong v6 address", nil, []string{tcpLine(loop6, 7197, "0A", "6001")}, "::2", 0},
		{"v4 wildcard", []string{tcpLine(any4, 7197, "0A", "6002")}, nil, "127.0.0.1", 51},
		{"v6 wildcard holds a v4 host", nil, []string{tcpLine(any6, 7197, "0A", "6003")}, "127.0.0.1", 52},
		{"v6 wildcard holds a v6 host", nil, []string{tcpLine(any6, 7197, "0A", "6003")}, "::1", 52},
		{"v4-mapped listener", nil, []string{tcpLine("0000000000000000FFFF00000100007F", 7197, "0A", "6003")}, "127.0.0.1", 52},
		{"established, not listening", []string{tcpLine(loop4, 7197, "01", "6004")}, nil, "127.0.0.1", 0},
		{"time wait", []string{tcpLine(loop4, 7197, "06", "6004")}, nil, "127.0.0.1", 0},
		{"other port", []string{tcpLine(loop4, 7198, "0A", "6001")}, nil, "127.0.0.1", 0},
		{"v4 entry is not a v6 host's", []string{tcpLine(loop4, 7197, "0A", "6001")}, nil, "::1", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := procEnv(t, fakeProc(t, c.tcp, c.tcp6, procs))
			if _, pid := procHolder(e, c.host, 7197); pid != c.want {
				t.Errorf("pid = %d, want %d", pid, c.want)
			}
		})
	}
}

// The service's main process is looked at first; another process is named only when its
// comm can be read, otherwise it is an unknown process with its pid.
func TestProcHolderMainPIDFirstAndUnreadableComm(t *testing.T) {
	root := fakeProc(t, []string{tcpLine(loop4, 7197, "0A", "5001")}, nil, map[int]procProc{
		1:    {comm: "init", sockets: []string{"5001"}}, // would win a scan in pid order
		4242: {comm: "gateway", sockets: []string{"5001"}},
	})
	f := newFake(t, "linux")
	f.env.ProcDir = root
	f.svc.mainPID = 4242
	if name, pid := procHolder(f.env, "127.0.0.1", 7197); pid != 4242 || name != "gateway (pid 4242)" {
		t.Errorf("holder = %q, %d, want the main process", name, pid)
	}
	root = fakeProc(t, []string{tcpLine(loop4, 7197, "0A", "5001")}, nil, map[int]procProc{
		77: {sockets: []string{"5001"}}, // no comm file
	})
	e := procEnv(t, root)
	name, pid := procHolder(e, "127.0.0.1", 7197)
	if pid != 77 || !strings.HasPrefix(name, unknownHolder) || strings.Contains(name, "gateway") {
		t.Errorf("holder = %q, %d, want an unknown process with its pid", name, pid)
	}
}

// portHolder falls back to /proc on Linux when lsof and ss are absent.
func TestPortHolderUsesProcWithoutTools(t *testing.T) {
	root := fakeProc(t, []string{tcpLine(loop4, 7197, "0A", "5001")}, nil,
		map[int]procProc{321: {comm: "nginx", sockets: []string{"5001"}}})
	f := newFake(t, "linux")
	delete(f.path, "lsof")
	delete(f.path, "ss")
	f.env.ProcDir = root
	if name, pid := portHolder(f.env, "127.0.0.1", 7197); name != "nginx (pid 321)" || pid != 321 {
		t.Errorf("holder = %q, %d", name, pid)
	}
	if len(f.run.outputs) != 0 {
		t.Errorf("ran %v with no tool on PATH", f.run.outputs)
	}
}

// Spec 052 AC17: lsof and ss look up by host and port, with an IPv6 host in brackets.
func TestPortHolderToolsFilterByHostAndPort(t *testing.T) {
	f := newFake(t, "linux")
	f.path["lsof"], f.path["ss"] = true, true
	f.env.ProcDir = t.TempDir()
	portHolder(f.env, "127.0.0.1", 7197)
	portHolder(f.env, "::1", 7298)
	want := []string{
		"lsof -nP -iTCP@127.0.0.1:7197 -sTCP:LISTEN -Fpc",
		"ss -Hltnp src 127.0.0.1:7197",
		"lsof -nP -iTCP@[::1]:7298 -sTCP:LISTEN -Fpc",
		"ss -Hltnp src [::1]:7298",
	}
	if !slices.Equal(f.run.outputs, want) {
		t.Errorf("commands = %q\nwant      %q", f.run.outputs, want)
	}
}

// lsof's and ss's answers carry the holder's pid back to preflight.
func TestPortHolderToolAnswersGivePID(t *testing.T) {
	f := newFake(t, "linux")
	f.path["lsof"], f.path["ss"] = true, true
	f.run.answers["lsof "] = "p4242\ncgateway\n"
	if name, pid := portHolder(f.env, "127.0.0.1", 7197); name != "gateway (pid 4242)" || pid != 4242 {
		t.Errorf("lsof holder = %q, %d", name, pid)
	}
	delete(f.run.answers, "lsof ")
	f.run.answers["ss "] = `LISTEN 0 4096 127.0.0.1:7197 0.0.0.0:* users:(("nginx",pid=88,fd=6))` + "\n"
	if name, pid := portHolder(f.env, "127.0.0.1", 7197); name != "nginx (pid 88)" || pid != 88 {
		t.Errorf("ss holder = %q, %d", name, pid)
	}
}

// Spec 052 AC16a: on macOS lsof runs as /usr/sbin/lsof, so a PATH without /usr/sbin works.
func TestPortHolderDarwinUsesAbsoluteLsof(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "lsof")
	if err := os.WriteFile(abs, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := lsofDarwin
	lsofDarwin = abs
	t.Cleanup(func() { lsofDarwin = old })
	f := newFake(t, "darwin") // lsof is not on this PATH
	f.run.answers[abs+" "] = "p901\ncnode\n"
	name, pid := portHolder(f.env, "127.0.0.1", 7197)
	if name != "node (pid 901)" || pid != 901 {
		t.Errorf("holder = %q, %d", name, pid)
	}
	if want := abs + " -nP -iTCP@127.0.0.1:7197 -sTCP:LISTEN -Fpc"; !slices.Equal(f.run.outputs, []string{want}) {
		t.Errorf("commands = %q, want [%q]", f.run.outputs, want)
	}
}

// Spec 052 AC15: the service's main pid, from systemctl and from launchctl.
func TestMainPID(t *testing.T) {
	f := newFake(t, "linux")
	sd := &systemd{env: f.env}
	f.run.answers["systemctl --user show -p MainPID --value llm-gateway.service"] = "4242\n"
	if got := sd.MainPID(); got != 4242 {
		t.Errorf("systemd MainPID = %d", got)
	}
	f.run.answers["systemctl --user show -p MainPID --value llm-gateway.service"] = "0\n"
	if got := sd.MainPID(); got != 0 {
		t.Errorf("systemd MainPID of a stopped unit = %d", got)
	}
	f.run.fail["systemctl --user show -p MainPID --value llm-gateway.service"] = true
	if got := sd.MainPID(); got != 0 {
		t.Errorf("systemd MainPID on error = %d", got)
	}

	m := newFake(t, "darwin")
	ld := &launchd{env: m.env}
	m.run.answers["launchctl print gui/1000/dev.llm-gateway"] = "dev.llm-gateway = {\n\tactive count = 1\n\tstate = running\n\tpid = 5150\n\tlast exit code = (never exited)\n}\n"
	if got := ld.MainPID(); got != 5150 {
		t.Errorf("launchd MainPID = %d", got)
	}
	m.run.answers["launchctl print gui/1000/dev.llm-gateway"] = "dev.llm-gateway = {\n\tstate = waiting\n\tlast exit code = 1\n}\n"
	if got := ld.MainPID(); got != 0 {
		t.Errorf("launchd MainPID of a job with no pid = %d", got)
	}
	if got := (noService{}).MainPID(); got != 0 {
		t.Errorf("noService MainPID = %d", got)
	}
}

// Spec 052 AC15: a busy port is the running gateway's only when its holder's pid is the
// service's main pid. A name alone never counts.
func TestPortsCreditedByPIDMatchOnly(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = "gateway (pid 4242)"
	f.svc.mainPID = 4242
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("pid match: exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7198, 7199 free on 127.0.0.1; 7197 held by the running gateway (pid 4242), reused")

	g := newFake(t, "linux")
	g.busy[7197] = "gateway (pid 4243)" // named gateway, but not the service's process
	g.svc.mainPID = 4242
	if code := g.install(InstallOptions{Check: true}); code == ExitOK {
		t.Fatalf("pid mismatch: exit %d, want a preflight failure\n%s", code, g.out)
	}
	containsFlat(t, g.out.String(), "7197 held by gateway (pid 4243)")
	lacks(t, g.out.String(), "held by the running gateway")
}

// E11: a gateway started by hand (the service has no main pid) holds the ports: it is named
// with its pid, not credited, and the row says to stop it or move the listener.
func TestPortsHandStartedGatewayIsNamedNotCredited(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = "gateway (pid 123)"
	f.svc.mainPID = 0
	if code := f.install(InstallOptions{Check: true}); code == ExitOK {
		t.Fatalf("exit %d, want a preflight failure\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7197 held by gateway (pid 123)")
	containsFlat(t, f.out.String(), "stop the process holding the port, or move that listener")
	lacks(t, f.out.String(), "held by the running gateway")
}

// Spec 052 AC16: an owner nothing could name is the gateway's when the port answers the
// gateway identity check, asked of that very port with the token file.
func TestPortsUnknownHolderCreditedByIdentity(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = ""
	f.identityErr = nil
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7198, 7199 free on 127.0.0.1; 7197 held by the running gateway (its identity answered), reused")
	want := "http://127.0.0.1:7197 " + f.paths().Token
	if f.paths().Token == "" || !slices.Contains(f.identityCalls, want) {
		t.Errorf("identity calls = %q, want one for %q", f.identityCalls, want)
	}
}

// Spec 052 AC16: an unnamed owner that fails the identity check stops the install; the
// row says the holder is unknown and the fix is to stop it or install lsof and ss.
func TestPortsUnknownHolderFailingIdentityStops(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = ""
	f.identityErr = errors.New("identity check failed (wrong answer)")
	if code := f.install(InstallOptions{Check: true}); code == ExitOK {
		t.Fatalf("exit %d, want a preflight failure\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7197 held by an unknown process")
	containsFlat(t, f.out.String(), "stop the program holding the port, or install lsof (and ss on Linux) so the owner can be named")
	lacks(t, f.out.String(), "held by the running gateway")
	m := newFake(t, "darwin")
	m.busy[7197] = ""
	m.identityErr = f.identityErr
	m.install(InstallOptions{Check: true})
	containsFlat(t, m.out.String(), "stop the program holding the port, or install lsof so the owner can be named")
}

// A named holder never reaches the identity check: its pid decides.
func TestPortsNamedHolderSkipsIdentity(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = "nginx (pid 42)"
	f.identityErr = nil // would credit anything it were asked about
	if code := f.install(InstallOptions{Check: true}); code == ExitOK {
		t.Fatalf("exit %d, want a preflight failure\n%s", code, f.out)
	}
	if len(f.identityCalls) != 0 {
		t.Errorf("identity asked of a named holder: %q", f.identityCalls)
	}
}

// Spec 052 #7: with no lsof or ss, another program holds the moved proxy port 7298 while
// the gateway is up on 7197 and answers its health route. The health answer credited 7298
// before; now only the identity check of that very port does, so install --check fails.
func TestPortsHealthAnswerAloneDoesNotCreditAnotherPort(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "lsof")
	delete(f.path, "ss")
	f.write(".config/llm-gateway/config.yaml", "effects:\n  network:\n    http_proxy_addr: 127.0.0.1:7298\n")
	f.env.ProcDir = t.TempDir()
	// What the real probe says with nothing to ask: an unknown owner, no pid.
	f.env.Ports = func(host string, p int) (bool, string, int) {
		f.probed = append(f.probed, host+":"+strconv.Itoa(p))
		if p == 7197 || p == 7298 {
			h, _ := portHolder(f.env, host, p)
			return false, h, 0
		}
		return true, "", 0
	}
	f.env.Fetch = func(url string) (string, error) {
		return `{"status":"ok","since":"2026-01-01T00:00:00Z"}`, nil // the gateway is up and healthy
	}
	f.env.Identity = func(url, _ string) error {
		if strings.HasPrefix(url, "http://127.0.0.1:7197") {
			return nil // the gateway is on 7197
		}
		return errors.New("not the gateway")
	}
	if code := f.install(InstallOptions{Check: true}); code == ExitOK {
		t.Fatalf("exit %d, want a preflight failure\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7298 held by an unknown process")
	lacks(t, f.out.String(), "7298 held by the running gateway")
	lacks(t, f.out.String(), "answers its health routes")
}
