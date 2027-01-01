package install

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// execRunner runs real commands.
type execRunner struct{}

func (execRunner) Output(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// Shell runs a command the user was shown and said yes to, with the terminal attached so
// sudo can ask for a password.
func (execRunner) Shell(line string, out io.Writer) error {
	cmd := exec.Command("sh", "-c", line)
	cmd.Stdout, cmd.Stderr = out, out
	if tty, err := os.Open("/dev/tty"); err == nil {
		defer func() { _ = tty.Close() }()
		cmd.Stdin = tty
	}
	return cmd.Run()
}

// RealEnv is the machine the command runs on.
func RealEnv(version string, in io.Reader, out io.Writer, loadConfig func(string) (config.Config, error)) *Env {
	home, _ := os.UserHomeDir()
	name := os.Getenv("USER")
	uid := os.Getuid()
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	exe, _ := os.Executable()
	dir, _ := os.Getwd()
	e := &Env{
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Home: home, Dir: dir, User: name, UID: uid, Root: uid == 0,
		Getenv:     os.Getenv,
		LookPath:   exec.LookPath,
		Run:        execRunner{},
		HTTPStatus: httpStatus,
		Dial: func(addr string) bool {
			c, err := net.DialTimeout("tcp", addr, time.Second)
			if err == nil {
				_ = c.Close()
			}
			return err == nil
		},
		Fetch: fetchBody,
		Identity: func(url, tokenFile string) error {
			return identity.Check(url, tokenFile, time.Second)
		},
		Now:         time.Now,
		FreeBytes:   freeBytes,
		In:          in,
		Out:         out,
		Interactive: isTerminal(in),
		Style:       styleWanted(outIsTerminal(out), os.Getenv("NO_COLOR")),
		OpenTTY:     func() (io.Reader, error) { return os.Open("/dev/tty") },
		Exe:         exe,
		Version:     version,
		LoadConfig:  loadConfig,
		Sleep:       time.Sleep,
		Interrupts:  interrupts,
	}
	e.Ports = func(host string, port int) (bool, string, int) { return probePort(e, host, port) }
	return e
}

// isTerminal says whether r is a terminal a person can answer on: a character device
// other than /dev/null, which is one too but only ever reads as end of file (install.sh
// hands it over when there is no terminal).
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

func httpStatus(url string) (int, error) {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// fetchBody GETs a loopback URL and returns its body, up to 4 MiB.
func fetchBody(url string) (string, error) {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return string(body), err
}

// outIsTerminal says out is a terminal, where colour, boxes and a spinner make sense.
func outIsTerminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	return ok && isatty(f)
}

// styleWanted is the one decision of the style: a terminal, and NO_COLOR unset or empty
// (no-color.org).
func styleWanted(terminal bool, noColor string) bool { return terminal && noColor == "" }
