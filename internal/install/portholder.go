package install

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// probePort binds the port for a moment to see if it is free; a busy port's holder is
// named with lsof, ss or /proc when one can (research D13), and its pid with it.
func probePort(e *Env, host string, port int) (bool, string, int) {
	l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err == nil {
		_ = l.Close()
		return true, "", 0
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		// The address is not usable here (not on this machine, IPv6 off): not a holder.
		return false, "cannot bind " + host + ": " + err.Error(), 0
	}
	name, pid := portHolder(e, host, port)
	return false, name, pid
}

// unknownHolder starts the holder of a busy port whose owner nothing could name.
const unknownHolder = "an unknown process"

// lsofDarwin is where macOS keeps lsof: /usr/sbin is not on every PATH (spec 052 AC16a).
// A variable so a test can point it at a file of its own.
var lsofDarwin = "/usr/sbin/lsof"

var ssUser = regexp.MustCompile(`users:\(\("([^"]+)",pid=(\d+)`)

// lsofCommand is the lsof to run, or "" when there is none: on macOS the absolute
// /usr/sbin/lsof when it exists, else lsof from PATH.
func lsofCommand(e *Env) string {
	if e.GOOS == "darwin" {
		if st, err := os.Stat(lsofDarwin); err == nil && !st.IsDir() {
			return lsofDarwin
		}
	}
	if _, err := e.LookPath("lsof"); err == nil {
		return "lsof"
	}
	return ""
}

// portHolder names the process listening on host:port and gives its pid: lsof, then ss,
// then (Linux) /proc. Both tools look up by host and port, so a listener on the same port
// of another address is not the holder (spec 052 AC17). A holder nothing could name has
// pid 0; with no tool at all its name says which tool is missing.
func portHolder(e *Env, host string, port int) (string, int) {
	hp := net.JoinHostPort(host, strconv.Itoa(port)) // brackets an IPv6 host
	lsof := lsofCommand(e)
	_, ssErr := e.LookPath("ss")
	if lsof != "" {
		out, _ := e.Run.Output(lsof, "-nP", "-iTCP@"+hp, "-sTCP:LISTEN", "-Fpc")
		var pid, cmd string
		for line := range strings.SplitSeq(out, "\n") {
			switch {
			case strings.HasPrefix(line, "p") && pid == "":
				pid = line[1:]
			case strings.HasPrefix(line, "c") && cmd == "":
				cmd = line[1:]
			}
		}
		if n, err := strconv.Atoi(pid); err == nil && cmd != "" {
			return fmt.Sprintf("%s (pid %d)", cmd, n), n
		}
	}
	if ssErr == nil {
		out, _ := e.Run.Output("ss", "-Hltnp", "src", hp)
		if m := ssUser.FindStringSubmatch(out); m != nil {
			n, _ := strconv.Atoi(m[2])
			return fmt.Sprintf("%s (pid %d)", m[1], n), n
		}
	}
	if e.GOOS == "linux" {
		if name, pid := procHolder(e, host, port); pid > 0 {
			return name, pid
		}
	}
	if lsof == "" && ssErr != nil {
		// Nothing to ask: the owner is unknown, which may be the running gateway itself
		// (spec 024 AC9, macos-v1.md B13).
		tool := "ss or lsof"
		if e.GOOS == "darwin" {
			tool = "lsof"
		}
		return unknownHolder + " (" + tool + " not found on PATH, so the owner cannot be named)", 0
	}
	return "", 0
}

// procHolder finds the owner of the listening socket on host:port from the /proc tree:
// the socket's inode in net/tcp and net/tcp6, then the process whose fds link to it. The
// service's main process is looked at first, so the usual answer is cheap. Another
// process is named only when its comm is readable; a process of another user shows its
// pid when its fds can be read, and is left out when they cannot.
func procHolder(e *Env, host string, port int) (string, int) {
	root := e.ProcDir
	if root == "" {
		root = "/proc"
	}
	inodes := listenInodes(root, host, port)
	if len(inodes) == 0 {
		return "", 0
	}
	holds := func(pid int) bool {
		fds, err := os.ReadDir(filepath.Join(root, strconv.Itoa(pid), "fd"))
		if err != nil {
			return false
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(root, strconv.Itoa(pid), "fd", fd.Name()))
			if err != nil {
				continue
			}
			if rest, ok := strings.CutPrefix(link, "socket:["); ok && inodes[strings.TrimSuffix(rest, "]")] {
				return true
			}
		}
		return false
	}
	name := func(pid int) string {
		if comm, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "comm")); err == nil {
			if c := strings.TrimSpace(string(comm)); c != "" {
				return fmt.Sprintf("%s (pid %d)", c, pid)
			}
		}
		return fmt.Sprintf("%s (pid %d)", unknownHolder, pid)
	}
	mainPID := e.service().MainPID()
	if mainPID > 0 && holds(mainPID) {
		return name(mainPID), mainPID
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", 0
	}
	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid <= 0 || pid == mainPID {
			continue
		}
		if holds(pid) {
			return name(pid), pid
		}
	}
	return "", 0
}

// listenInodes is the set of inodes of sockets in LISTEN state on port that a bind of
// host would collide with: bound to host itself or to the wildcard address.
func listenInodes(root, host string, port int) map[string]bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") {
		ip = net.IPv4(127, 0, 0, 1)
	}
	if ip == nil {
		return nil
	}
	v4, v6 := procAddrs(ip)
	want := map[string][]string{"net/tcp": v4, "net/tcp6": v6}
	suffix := fmt.Sprintf(":%04X", port)
	out := map[string]bool{}
	for file, addrs := range want {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			f := strings.Fields(line)
			// sl local_address rem_address st tx:rx tr:when retrnsmt uid timeout inode
			if len(f) < 10 || f[3] != "0A" {
				continue
			}
			addr, ok := strings.CutSuffix(strings.ToUpper(f[1]), suffix)
			if ok && slices.Contains(addrs, addr) {
				out[f[9]] = true
			}
		}
	}
	return out
}

// procAddrs are the local addresses, as /proc/net/tcp and tcp6 write them, that a
// listener must have to hold ip: ip itself or the wildcard. Each 32-bit word is printed in
// the machine's byte order, so on the little-endian machines /proc is read on, 127.0.0.1
// is 0100007F.
func procAddrs(ip net.IP) (v4, v6 []string) {
	zero := strings.Repeat("0", 32)
	if ip4 := ip.To4(); ip4 != nil {
		mapped := make(net.IP, 0, 16)
		mapped = append(mapped, make([]byte, 10)...)
		mapped = append(mapped, 0xff, 0xff)
		mapped = append(mapped, ip4...)
		return []string{procWords(ip4), "00000000"}, []string{zero, procWords(mapped)}
	}
	return nil, []string{procWords(ip.To16()), zero}
}

// procWords writes b (a multiple of 4 bytes) as /proc does: each 4-byte word reversed.
func procWords(b []byte) string {
	var sb strings.Builder
	for i := 0; i+4 <= len(b); i += 4 {
		w := []byte{b[i+3], b[i+2], b[i+1], b[i]}
		sb.WriteString(strings.ToUpper(hex.EncodeToString(w)))
	}
	return sb.String()
}
