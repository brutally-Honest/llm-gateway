package install

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// probe is one address preflight binds for a moment: a listener of the config.
type probe struct {
	host string
	port int
}

// label is the port alone on 127.0.0.1, the host and port otherwise.
func (q probe) label() string {
	if q.host == "127.0.0.1" {
		return strconv.Itoa(q.port)
	}
	return net.JoinHostPort(q.host, strconv.Itoa(q.port))
}

// listenerProbes is the address of each listener cfg binds (config.Listeners: the API, the
// UI and the proxies that are on), by port, without repeats. An address that does not
// split into host and port, or that config.CheckListenAddr refuses (off loopback), is left
// out even if the loader let it through; config loading refuses it where it is reported.
func listenerProbes(cfg config.Config) []probe {
	var out []probe
	for _, l := range config.Listeners(cfg) {
		host, p, err := net.SplitHostPort(l.Addr)
		port, convErr := strconv.Atoi(p)
		if err != nil || convErr != nil || config.CheckListenAddr(l.Key, l.Addr) != nil {
			continue // a refused address is never bound; the plan reports it
		}
		if q := (probe{host, port}); !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	slices.SortFunc(out, func(a, b probe) int {
		if a.port != b.port {
			return a.port - b.port
		}
		return strings.Compare(a.host, b.host)
	})
	return out
}

// preflightConfig is the config the service will read, for the addresses to probe. With no
// config file yet, or one that cannot be read, it is the defaults: the plan reports an
// unreadable config once, where it refuses it (spec 052 AC8, E9, E10).
func preflightConfig(e *Env, path string) config.Config {
	if e.LoadConfig == nil {
		return config.Defaults()
	}
	if _, err := os.Stat(path); err != nil {
		return config.Defaults()
	}
	cfg, err := e.LoadConfig(path)
	if err != nil {
		return config.Defaults()
	}
	return cfg
}

// Dep is one row of the preflight table.
type Dep struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
	Detail   string `json:"detail"`            // version or path when found; the reason when not
	Meaning  string `json:"meaning,omitempty"` // what missing means for the user
	Pkg      string `json:"-"`                 // the package that provides it, "" if none
	Manual   string `json:"-"`                 // manual steps when nothing can install it
	Offer    string `json:"-"`                 // an install command other than a package (the client's installer)
	Skipped  bool   `json:"skipped,omitempty"` // not checked because a flag turned it off
}

// Mark is ✓ found, ! missing and required, – optional and missing (spec 052 #33).
func (d Dep) Mark() string {
	switch {
	case d.Found:
		return markOK
	case d.Required:
		return markTodo
	default:
		return markOff
	}
}

// Preflight is the result of the checks, re-runnable per dependency after an offer.
type Preflight struct {
	Deps      []Dep
	Paths     Paths
	FreeBytes uint64
	FreeKnown bool
	PkgMgr    string // apt, dnf, pacman, brew or ""

	cfg    config.Config // what the ports check probes: the config, or the defaults
	probes []probe
	env    *Env
	client Client
	opts   checkOpts
	manual []Dep // missing, and nothing can install them: printed under Do by hand
}

type checkOpts struct {
	noService bool
}

// runPreflight runs every check.
func runPreflight(e *Env, c Client, o checkOpts) *Preflight {
	p := &Preflight{Paths: paths(e, c), env: e, client: c, opts: o}
	p.PkgMgr = detectPkgMgr(e)
	p.cfg = preflightConfig(e, p.Paths.Config)
	p.probes = listenerProbes(p.cfg)
	for _, id := range p.ids() {
		p.Deps = append(p.Deps, p.check(id))
	}
	p.FreeBytes, p.FreeKnown = freeAt(e, p.Paths.DataDir)
	return p
}

func (p *Preflight) ids() []string {
	ids := []string{"platform", "client", "service-manager", "ports", "shell", "git"}
	if p.env.GOOS == "linux" {
		ids = append(ids, "bwrap", "socat", "apparmor")
	} else {
		ids = append(ids, "sandbox")
	}
	return append(ids, "docker")
}

// recheck runs one dependency's check again, after an offer ran its command.
func (p *Preflight) recheck(id string) Dep {
	d := p.check(id)
	for i := range p.Deps {
		if p.Deps[i].ID == id {
			p.Deps[i] = d
		}
	}
	return d
}

func (p *Preflight) dep(id string) (Dep, bool) {
	for _, d := range p.Deps {
		if d.ID == id {
			return d, true
		}
	}
	return Dep{}, false
}

func (p *Preflight) found(id string) bool {
	d, ok := p.dep(id)
	return ok && d.Found
}

// SandboxOK says whether Claude Code's sandbox prerequisites all passed (research D5).
func (p *Preflight) SandboxOK() bool {
	if p.env.GOOS == "linux" {
		return p.found("bwrap") && p.found("socat") && p.found("apparmor")
	}
	return p.found("sandbox")
}

// MissingRequired lists the required dependencies still missing.
func (p *Preflight) MissingRequired() []Dep {
	var out []Dep
	for _, d := range p.Deps {
		if d.Required && !d.Found && !d.Skipped {
			out = append(out, d)
		}
	}
	return out
}

func (p *Preflight) check(id string) Dep {
	e := p.env
	switch id {
	case "platform":
		d := Dep{ID: id, Name: "OS and CPU", Required: true, Detail: e.GOOS + "/" + e.GOARCH}
		d.Found = (e.GOOS == "linux" || e.GOOS == "darwin") && (e.GOARCH == "amd64" || e.GOARCH == "arm64")
		if !d.Found {
			d.Meaning = "only Linux and macOS on amd64 or arm64 are supported"
			d.Manual = "run the gateway on Linux or macOS (amd64 or arm64)"
		}
		return d
	case "client":
		return p.checkClient()
	case "service-manager":
		d := Dep{ID: id, Name: "Service manager", Required: true}
		if p.opts.noService {
			d.Skipped = true
			d.Detail = "skipped (--no-service): the gateway won't start at login"
			return d
		}
		d.Found, d.Detail = e.service().Check()
		if !d.Found {
			d.Meaning = "no login service; re-run with --no-service to start the gateway by hand"
			d.Manual = noServiceHelp(e)
		}
		return d
	case "ports":
		return p.checkPorts()
	case "shell":
		d := Dep{ID: id, Name: "Shell"}
		sh, rc := shellRC(e)
		if rc != "" {
			d.Found, d.Detail = true, sh+"  "+p.Paths.tilde(rc)
		} else {
			name := sh
			if name == "" {
				name = "unknown ($SHELL unset)"
			}
			d.Detail = name
			d.Meaning = "the claude function is printed for you to add by hand"
			d.Manual = "add the lines gateway install prints to " + manualRC(sh)
		}
		return d
	case "git":
		d := p.checkCmd(id, "git", false, "git", "file diffs only from stored copies of small text files")
		if d.Found {
			if out, err := e.Run.Output(d.Detail, "--version"); err == nil {
				d.Detail = strings.TrimPrefix(firstLine(out), "git version ")
			}
		}
		return d
	case "bwrap":
		return p.checkCmd(id, "bwrap", false, "bubblewrap", "no sandbox: Bash traffic that ignores HTTPS_PROXY is not seen")
	case "socat":
		return p.checkCmd(id, "socat", false, "socat", "no sandbox: Bash traffic that ignores HTTPS_PROXY is not seen")
	case "apparmor":
		return p.checkAppArmor()
	case "sandbox":
		// macOS: Seatbelt is built in (research, Dependencies).
		return Dep{ID: id, Name: "Sandbox (Seatbelt)", Found: true, Detail: "built in"}
	case "docker":
		d := p.checkCmd(id, "docker", false, "", "no observability stack (`make observability-up`)")
		d.Manual = "install Docker from https://docs.docker.com/get-docker/ (only for the observability stack)"
		return d
	}
	return Dep{ID: id, Name: id}
}

// checkCmd finds a command on PATH.
func (p *Preflight) checkCmd(id, cmd string, required bool, pkg, meaning string) Dep {
	d := Dep{ID: id, Name: cmd, Required: required, Pkg: pkg}
	if path, err := p.env.LookPath(cmd); err == nil {
		d.Found, d.Detail = true, path
		return d
	}
	d.Detail = "not found"
	d.Meaning = meaning
	return d
}

// clientPath finds the client's binary on PATH, or in binDir when it was just installed by
// the offer but ~/.local/bin is not on this PATH yet (spec E5).
func clientPath(e *Env, c Client, binDir string) (string, bool) {
	if path, err := e.LookPath(c.Binary); err == nil {
		return path, true
	}
	local := filepath.Join(binDir, c.Binary)
	if st, err := os.Stat(local); err == nil && !st.IsDir() {
		return local, true
	}
	return "", false
}

func (p *Preflight) checkClient() Dep {
	e, c := p.env, p.client
	d := Dep{ID: "client", Name: c.Name, Required: true, Offer: c.InstallerCmd}
	path, found := clientPath(e, c, p.Paths.BinDir)
	if !found {
		d.Detail = "not found"
		d.Meaning = "required: the gateway wires " + c.Name + "; " + c.LoginNote
		d.Manual = c.InstallerCmd
		return d
	}
	d.Found, d.Detail = true, p.Paths.tilde(path)
	if out, err := e.Run.Output(path, c.VersionArgs...); err == nil && firstLine(out) != "" {
		d.Detail = firstLine(out) + "  " + p.Paths.tilde(path)
	}
	return d
}

func (p *Preflight) checkPorts() Dep {
	labels := make([]string, 0, len(p.probes))
	hosts := make([]string, 0, 1)
	for _, q := range p.probes {
		labels = append(labels, q.label())
		if !slices.Contains(hosts, q.host) {
			hosts = append(hosts, q.host)
		}
	}
	d := Dep{ID: "ports", Name: "Ports", Required: true}
	list := strings.Join(labels, ", ")
	where := strings.Join(hosts, ", ")
	var busy, gw []string
	byHealth := false
	answers := p.gatewayAnswers()
	for _, q := range p.probes {
		free, holder := p.env.Ports(q.host, q.port)
		switch {
		case free:
		case isGatewayHolder(holder):
			gw = append(gw, q.label()) // the running gateway: an upgrade (spec E2)
		case isUnknownHolder(holder) && answers():
			// No tool named the owner, but this gateway answers there (spec 025 AC3).
			gw = append(gw, q.label())
			byHealth = true
		default:
			if holder == "" {
				holder = unknownHolder
			}
			busy = append(busy, fmt.Sprintf("%s held by %s", q.label(), holder))
		}
	}
	if len(busy) > 0 {
		d.Detail = strings.Join(busy, "; ")
		d.Meaning = "the gateway listens on " + where + ", ports " + list
		d.Manual = "stop the process holding the port, or move that listener in the config " +
			"(docs/install.md, Troubleshooting), then run the installer again"
		return d
	}
	d.Found = true
	d.Detail = list + " free on " + where
	if len(gw) > 0 {
		d.Detail = list + " free on " + where + " (" + strings.Join(gw, ", ") + " held by the running gateway)"
		if byHealth {
			d.Detail = list + " free on " + where + " (" + strings.Join(gw, ", ") + " held by the running gateway: " +
				"no lsof or ss to name the owner, but it answers its health routes)"
		}
	}
	return d
}

func isGatewayHolder(holder string) bool {
	return holder == "gateway" || strings.HasPrefix(holder, "gateway ")
}

func isUnknownHolder(holder string) bool {
	return holder == "" || strings.HasPrefix(holder, unknownHolder)
}

// gatewayAnswers says whether this gateway holds the probed ports. The health routes are
// asked once, on the configured API and UI addresses: if either answers as this gateway,
// all its listener ports are its own. The proxies have no health route, and the UI holds
// its port without answering while it warms up after a restart (research D6).
func (p *Preflight) gatewayAnswers() func() bool {
	var asked, ours bool
	return func() bool {
		if !asked {
			asked = true
			ours = p.answersWith("http://"+p.cfg.ListenAddr+"/healthz", isAPIHealth) ||
				(config.UIServed(p.cfg) && p.answersWith("http://"+p.cfg.UI.ListenAddr+"/api/health", isUIHealth))
		}
		return ours
	}
}

func (p *Preflight) answersWith(url string, ours func(body string) bool) bool {
	if p.env.Fetch == nil {
		return false
	}
	body, err := p.env.Fetch(url)
	return err == nil && ours(body)
}

// healthBody is the part of this gateway's health bodies preflight reads. GET /healthz is
// observability.Health; GET /api/health is that object with "ok" beside it. Every other
// field (counts, reason, unwatched_folders) is ignored, so adding one never breaks this.
type healthBody struct {
	OK     bool       `json:"ok"`
	Status string     `json:"status"`
	Since  *time.Time `json:"since"`
}

// isAPIHealth says whether body is the API's /healthz answer. Its status is "ok", or
// "degraded" when capture lost something: a degraded gateway still serves, so it is still
// ours. The shape is a non-empty status and since, the process start that every answer
// carries; a bare {"status":"ok"} from some other service is not taken for this gateway.
// Invalid JSON is not ours.
func isAPIHealth(body string) bool {
	var h healthBody
	if json.Unmarshal([]byte(body), &h) != nil {
		return false
	}
	return h.Status != "" && h.Since != nil
}

// isUIHealth says whether body is the UI's /api/health answer: "ok" true says the UI is
// serving. Invalid JSON is not ours.
func isUIHealth(body string) bool {
	var h healthBody
	return json.Unmarshal([]byte(body), &h) == nil && h.OK
}

// checkAppArmor passes unless Ubuntu's unprivileged-userns restriction is on with no
// bwrap profile, which makes Claude Code run commands unsandboxed (spec E6).
func (p *Preflight) checkAppArmor() Dep {
	e := p.env
	d := Dep{ID: "apparmor", Name: "AppArmor (bwrap)", Found: true, Detail: "no restriction"}
	restrict := e.AppArmorRestrict
	if restrict == "" {
		restrict = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
	}
	data, err := os.ReadFile(restrict)
	if err != nil || strings.TrimSpace(string(data)) != "1" {
		return d
	}
	dir := e.AppArmorDir
	if dir == "" {
		dir = "/etc/apparmor.d"
	}
	if _, err := os.Stat(filepath.Join(dir, "bwrap")); err == nil {
		d.Detail = "restricted, bwrap profile present"
		return d
	}
	d.Found = false
	d.Detail = "unprivileged user namespaces restricted, no bwrap profile"
	d.Meaning = "no sandbox: Claude Code runs Bash unsandboxed until bwrap has a profile"
	d.Manual = "add the bwrap AppArmor profile from https://code.claude.com/docs/en/sandboxing (needs sudo; the installer never does it)"
	return d
}

// shellRC is the shell named by $SHELL and the startup file the function goes in, or ""
// for a shell other than zsh or bash (research D11).
func shellRC(e *Env) (string, string) {
	sh := filepath.Base(e.Getenv("SHELL"))
	if e.Getenv("SHELL") == "" {
		sh = ""
	}
	switch sh {
	case "zsh":
		dir := e.Getenv("ZDOTDIR")
		if dir == "" {
			dir = e.Home
		}
		return sh, filepath.Join(dir, ".zshrc")
	case "bash":
		if e.GOOS == "darwin" {
			return sh, filepath.Join(e.Home, ".bash_profile")
		}
		return sh, filepath.Join(e.Home, ".bashrc")
	}
	return sh, ""
}

// manualRC is where the lines go for a shell the installer does not edit.
func manualRC(sh string) string {
	switch sh {
	case "fish":
		return "~/.config/fish/config.fish (fish needs its own syntax: a `function claude … end` with the same body)"
	case "ksh", "mksh":
		return "~/.kshrc"
	case "sh", "dash":
		return "~/.profile"
	}
	return "your shell's startup file"
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

// freeAt is the free space of the nearest folder of path that exists.
func freeAt(e *Env, path string) (uint64, bool) {
	for dir := path; dir != ""; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir); err == nil {
			return e.FreeBytes(dir)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return 0, false
}

// render prints the table and the paths under it (spec AC1).
func (p *Preflight) render() {
	e := p.env
	e.heading("Preflight")
	for _, d := range p.Deps {
		label := "required"
		if !d.Required {
			label = "optional"
		}
		mark := d.Mark()
		if d.Skipped {
			mark = markOff
		}
		e.row(mark, d.Name, label, d.Detail)
		if !d.Found && !d.Skipped && d.Meaning != "" {
			e.more("→ " + d.Meaning)
		}
	}
	e.printf("\n")
	e.heading("Environment")
	e.kv("Install location", p.Paths.tilde(p.Paths.BinDir))
	e.kv("Config", p.Paths.tilde(p.Paths.ConfigDir))
	e.kv("Data", p.Paths.tilde(p.Paths.DataDir))
	if p.FreeKnown {
		e.kv("Free disk", humanBytes(p.FreeBytes))
	}
	pm := p.PkgMgr
	if pm == "" {
		pm = "none found"
	}
	e.kv("Package manager", pm)
	e.printf("\n")
}

// offers asks to install each missing dependency something can install, in table order
// (spec AC4–AC7). It returns false when a required dependency is still missing.
func (p *Preflight) offers(installDeps bool) bool {
	e := p.env
	var manual []Dep
	for _, d := range append([]Dep(nil), p.Deps...) {
		if d.Found || d.Skipped {
			continue
		}
		cmd := d.Offer
		if cmd == "" && d.Pkg != "" {
			cmd = pkgCommand(p.PkgMgr, d.Pkg, e.Root)
		}
		if cmd == "" {
			manual = append(manual, d)
			continue
		}
		e.hang("", fmt.Sprintf("%s is missing (%s). To install it, the installer would run:", d.Name, reqWord(d)))
		e.command("    ", cmd)
		if d.ID == "client" {
			e.hang("  ", fmt.Sprintf("This is %s's official installer. Logging in stays with you: %s", p.client.Name, p.client.LoginNote))
		}
		yes := installDeps
		if installDeps {
			e.printf("Run it now? [y/N] yes (--install-deps)\n")
		} else {
			yes = e.ask("Run it now?", false)
		}
		if !yes {
			e.printf("  Skipped.\n\n")
			continue
		}
		if err := e.Run.Shell(cmd, e.Out); err != nil {
			e.hang("  ", fmt.Sprintf("The command failed: %v", err))
		}
		if nd := p.recheck(d.ID); nd.Found {
			e.hang("  ", fmt.Sprintf("%s now found: %s", nd.Name, nd.Detail))
			e.printf("\n")
		} else {
			e.printf("  %s is still missing.\n\n", nd.Name)
		}
	}
	p.manual = manual // printed once, under Do by hand, with the plan's own steps
	return len(p.MissingRequired()) == 0
}

func reqWord(d Dep) string {
	if d.Required {
		return "required"
	}
	return "optional"
}

// printManual prints the one "Do by hand" section: the dependencies nothing can install,
// then the plan's own steps (start the gateway, add the shell lines), each once. With
// nothing to say it prints nothing.
func (p *Preflight) printManual(deps []Dep, pl *plan) {
	e := p.env
	deps = slices.Clone(deps)
	sort.SliceStable(deps, func(i, j int) bool { return deps[i].Required && !deps[j].Required })
	type row struct {
		d     Dep
		steps string
	}
	var rows []row
	for _, d := range deps {
		if d.ID == "shell" {
			continue // the plan's step below carries the lines
		}
		steps := d.Manual
		if steps == "" && d.Pkg != "" {
			steps = manualPkgSteps(e.GOOS, d.Pkg)
		}
		if steps != "" {
			rows = append(rows, row{d, steps})
		}
	}
	start := pl != nil && !pl.service
	lines := pl != nil && pl.manual != ""
	if len(rows) == 0 && !start && !lines {
		return
	}
	e.heading("Do by hand")
	for _, r := range rows {
		state := "required"
		if !r.d.Required {
			state = "optional"
		}
		steps := r.steps
		if r.d.Offer != "" && steps == r.d.Offer {
			steps = unbreakable(steps) // a command to copy
		}
		e.row(r.d.Mark(), r.d.Name, state, steps)
	}
	if start {
		e.item(2, markTodo, "Start the gateway (it won't start at login):")
		e.command("      ", manualStart(pl.paths))
	}
	if lines {
		e.item(2, markTodo, "Add these lines to "+pl.manualTo+":")
		e.code("      ", pl.manual)
	}
	e.printf("\n")
}

func manualPkgSteps(goos, pkg string) string {
	if goos == "darwin" {
		return "install Homebrew (https://brew.sh), then `brew install " + pkg + "`; the installer never installs a package manager"
	}
	return "install the `" + pkg + "` package with your distribution's package manager"
}

func noServiceHelp(e *Env) string {
	if e.GOOS == "linux" {
		return "no systemd user session (common in containers, WSL and minimal distros): run `gateway install --no-service` and start the gateway by hand"
	}
	return "launchd is not reachable for this user: run `gateway install --no-service` and start the gateway by hand"
}

func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// installedDeps names the dependencies that are installed on this machine, in preflight
// order, for uninstall's keep list (spec 024 AC8, spec AC13). A dependency counts only when
// its command is found: the client as checkClient finds it, the others on PATH. The OS, the
// service manager, ports, the shell and built-in parts are left out.
func installedDeps(e *Env, c Client, binDir string) []string {
	commands := map[string]struct{ name, cmd string }{
		"git":    {"git", "git"},
		"bwrap":  {"bubblewrap", "bwrap"},
		"socat":  {"socat", "socat"},
		"docker": {"Docker", "docker"},
	}
	var out []string
	for _, id := range (&Preflight{env: e}).ids() {
		if id == "client" {
			if _, found := clientPath(e, c, binDir); found {
				out = append(out, c.Name)
			}
			continue
		}
		if dep, ok := commands[id]; ok {
			if _, err := e.LookPath(dep.cmd); err == nil {
				out = append(out, dep.name)
			}
		}
	}
	return out
}
