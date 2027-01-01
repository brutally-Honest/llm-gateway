package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/install"
	"github.com/brutally-honest/llm-gateway/internal/protocols/anthropic"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// The install commands write text for a person, like the viewer (ADR 0007), to d.stdout.

const helpText = `gateway — an observability-first LLM gateway

Usage:
  gateway [-config <path>]     run the gateway (what the login service runs)
  gateway install [flags]      set up the gateway, its login service and the claude function
  gateway uninstall [flags]    remove what install set up; keeps your config and data
  gateway doctor [--json]      check the install and the running gateway
  gateway hooks print          print the Claude Code settings document
  gateway probe                check that the real gateway answers (the claude function runs it)
  gateway launch-settings      write the settings file of one launch (the claude function runs it)
  gateway app-hook             hand over one event of a Claude app session (its hooks run it)
  gateway dump                 read the capture store
  gateway sessions [flags]     list sessions (--since 7d, --limit N, --account <name>, --source terminal|app, --json)
  gateway turns <session-id>   one session's turns (--json)
  gateway agents <session-id>  who did what in one session (--json)
  gateway files [<path>]       files changed in a range, or one file's history (--json)
  gateway tools [flags]        tool run times (--since 7d, --account <name>, --source terminal|app or --session <id>, --json)
  gateway costs [flags]        cost by model and agent (--since 30d, --account <name>, --source terminal|app, --json)
  gateway time [flags]         where the time in turns went (--since 7d, --account <name>, --source terminal|app, --json)
  gateway storage [--json]     the disk space the store takes, and older calls still being made smaller
  gateway export <session-id>  write sessions as Markdown or JSON (up to 20 ids; -o <file>, mode 0600)
  gateway prune [flags]        delete data older than N days (--older-than 30d; asks first)
  gateway keep-days [N|forever]
                               show or set how many days data is kept (asks first; --json)
  gateway help                 this text (also -h, --help)
  gateway --version            print the version

Run "gateway <command> --help" for a command's flags.
Install guide: ` + install.DocsURL + `
`

const installHelp = `Usage: gateway install [--yes] [--install-deps] [--no-shell] [--no-service] [--check] [--dry-run]
                       [--app-sessions | --no-app-sessions] [--keep-days <N|forever>]

Checks what the gateway needs (the preflight table), offers to install what is missing,
shows the plan, asks, then writes the config (only if none exists), the Claude Code
settings file, the login service and the claude function, and waits for /healthz.
It asks once whether to also record Claude Code sessions in the Claude desktop app.
When it writes a new config it asks how many days of data to keep.
Running it again upgrades: config and data are kept, managed files rewritten.

  --check         preflight only: no offers, nothing written or run
  --dry-run       preflight, then every file it would write (contents or diff) and every
                  command it would run; nothing written or run
  --yes           do not ask "Proceed?" (or before replacing a hand-written setup);
                  does NOT install dependencies: skips every offer without asking
  --install-deps  answer yes to every offer to install a missing dependency
  --no-shell      do not add the claude function to your shell's startup file
  --no-service    no login service: the gateway won't start at login
  --app-sessions  record Claude Code sessions in the desktop app: add hooks to your
                  ~/.claude/settings.json (or $CLAUDE_CONFIG_DIR/settings.json)
  --no-app-sessions
                  do not record them, and take those hooks out again
  --keep-days <N|forever>
                  for a new config: keep data for N days (older sessions are deleted for
                  good) or forever, without asking. With --yes and no --keep-days, and in
                  a dry run, data is kept forever. An existing config is not changed

Guide: ` + install.DocsURL + `
`

const uninstallHelp = `Usage: gateway uninstall [--yes] [--force] [--purge]

Shows what will be removed and kept, asks, then stops and removes the login service,
removes the claude function's marker block (putting back a function it replaced) and the
settings file, and takes its own hooks out of your Claude settings file. The config,
the captured data and the gateway binary are kept (see --purge). No dependency is
ever uninstalled.

  --yes    do not ask; run from a session routed through this gateway it still asks
           before stopping the service, since that cuts the session off
  --force  with --yes, do not ask that either
  --purge  also delete the config folder (~/.config/llm-gateway) and the data folder
           the config's capture.dir names (the one the service stores in); asks once
           more, naming both and the size. The macOS logs and the startup-error record
           are kept

A replaced service file of your own is put back as it was before install: enabled at
login and running again if it was.

Guide: ` + install.DocsURL + `#uninstall
`

const doctorHelp = `Usage: gateway doctor [--json]

Checks the dependencies and the live install: the binary, the login service, each
listener, the config, the Claude Code settings file, the claude function, hooks, the
recording of Claude app sessions, the store and leftovers of an older install. Each
is pass, warn or fail with a fix and a link. Exits 1 on any fail.

  --json  print the checks as one JSON document

Guide: ` + install.DocsURL + `#doctor
`

func runHelp(d deps) int {
	_, _ = io.WriteString(d.stdout, helpText)
	return exitOK
}

// installCmd parses one install command's flags; ok is false when it already printed
// usage or an error, and code is then the exit code.
func installFlags(d deps, name, help string, define func(*flag.FlagSet)) (ok bool, code int) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	define(fs)
	switch err := fs.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		_, _ = io.WriteString(d.stdout, help)
		return false, exitOK
	case err != nil:
		_, _ = fmt.Fprintf(d.stdout, "gateway %s: %v\n\n%s", name, err, help)
		return false, install.ExitUsage
	case fs.NArg() > 0:
		_, _ = fmt.Fprintf(d.stdout, "gateway %s: unexpected argument %q\n\n%s", name, fs.Arg(0), help)
		return false, install.ExitUsage
	}
	return true, 0
}

func runInstall(d deps) int {
	var o install.InstallOptions
	if ok, code := installFlags(d, "install", installHelp, func(fs *flag.FlagSet) {
		fs.BoolVar(&o.Yes, "yes", false, "")
		fs.BoolVar(&o.InstallDeps, "install-deps", false, "")
		fs.BoolVar(&o.NoShell, "no-shell", false, "")
		fs.BoolVar(&o.NoService, "no-service", false, "")
		fs.BoolVar(&o.Check, "check", false, "")
		fs.BoolVar(&o.DryRun, "dry-run", false, "")
		fs.BoolVar(&o.AppSessions, "app-sessions", false, "")
		fs.BoolVar(&o.NoAppSessions, "no-app-sessions", false, "")
		fs.Func("keep-days", "", func(v string) error {
			days, ok := ui.ParseKeep(v)
			if !ok {
				return errors.New("want a whole number of days from 1 to 36500, or forever")
			}
			o.KeepDays = &days
			return nil
		})
	}); !ok {
		return code
	}
	if o.AppSessions && o.NoAppSessions {
		_, _ = fmt.Fprintf(d.stdout, "gateway install: --app-sessions and --no-app-sessions cannot go together\n\n%s", installHelp)
		return install.ExitUsage
	}
	return install.Install(installEnv(d), claudeClient(), o)
}

func runUninstall(d deps) int {
	var o install.UninstallOptions
	if ok, code := installFlags(d, "uninstall", uninstallHelp, func(fs *flag.FlagSet) {
		fs.BoolVar(&o.Yes, "yes", false, "")
		fs.BoolVar(&o.Purge, "purge", false, "")
		fs.BoolVar(&o.Force, "force", false, "")
	}); !ok {
		return code
	}
	return install.Uninstall(installEnv(d), claudeClient(), o)
}

func runDoctor(d deps) int {
	var o install.DoctorOptions
	if ok, code := installFlags(d, "doctor", doctorHelp, func(fs *flag.FlagSet) {
		fs.BoolVar(&o.JSON, "json", false, "")
	}); !ok {
		return code
	}
	return install.Doctor(installEnv(d), claudeClient(), o)
}

func installEnv(d deps) *install.Env {
	if d.installEnv != nil {
		return d.installEnv
	}
	e := install.RealEnv(version, d.stdin, d.stdout, loadInstallConfig(d.lookupEnv))
	e.PlanStore = planStore
	return e
}

// planStore is install's look at a store that is already there. It only reads it.
func planStore(dir string, days int) (install.StorePlan, error) {
	ctx, cancel := context.WithTimeout(context.Background(), planStoreTimeout)
	defer cancel()
	var out install.StorePlan
	total, err := store.SessionCount(ctx, dir)
	if err != nil {
		return out, err
	}
	out.Total = total
	if days == 0 {
		return out, nil
	}
	cutoff, err := store.PruneCutoff(time.Now(), days)
	if err != nil {
		return out, err
	}
	p, err := store.PlanDir(ctx, dir, cutoff)
	if err != nil {
		return out, err
	}
	out.Sessions, out.Calls, out.HookEvents, out.Effects = p.Sessions, p.Exchanges, p.HookEvents, p.Effects
	out.BlobFiles, out.BlobBytes, out.InlineBytes = p.BlobFiles, p.BlobBytes, p.InlineBytes
	out.Deletes = ui.PlanDeletes(p)
	return out, nil
}

// planStoreTimeout bounds install's look at a store.
const planStoreTimeout = 2 * time.Minute

// loadInstallConfig loads the config file as the login service will: from the file and
// defaults, with none of this shell's GATEWAY_* overrides, which the service never sees.
func loadInstallConfig(lookupEnv func(string) (string, bool)) func(string) (config.Config, error) {
	return func(path string) (config.Config, error) {
		adapters, _ := registered()
		// HOME only: this shell's XDG_DATA_HOME is not the service's (spec 052 #3), so
		// an unset capture.dir stays "" and the installer resolves it from the service.
		env := func(k string) (string, bool) {
			if k == "HOME" {
				return lookupEnv(k)
			}
			return "", false
		}
		cfg, _, err := config.Load(config.Options{Path: filepath.Clean(path), LookupEnv: env, Upstreams: upstreamSpecs(adapters)})
		var ce *config.Error
		if errors.As(err, &ce) {
			msg := ce.Message() // the key, the value of a refused listener, the reason
			if ce.Line > 0 {
				msg += fmt.Sprintf(" (line %d)", ce.Line)
			}
			return cfg, errors.New(msg)
		}
		return cfg, err
	}
}

// claudeClient is the one client the installer wires (023 research D3).
func claudeClient() install.Client {
	baseURL := func(cfg config.Config) string {
		return "http://" + cfg.ListenAddr + anthropic.Adapter{}.Prefix()
	}
	return install.Client{
		Name:         "Claude Code",
		Binary:       claudecode.Binary,
		VersionArgs:  []string{"--version"},
		InstallerCmd: claudecode.InstallerCmd,
		LoginNote:    claudecode.LoginNote,
		SettingsFile: claudecode.SettingsFile,
		Settings: func(cfg config.Config, sandbox bool) []byte {
			n := netSettings(cfg)
			if n != nil {
				n.Sandbox = n.Sandbox && sandbox
			}
			return claudecode.InstallSettings(cfg.ListenAddr, baseURL(cfg), n)
		},
		CheckSettings: func(data, want []byte, cfg config.Config) string {
			return claudecode.CheckSettings(data, want, cfg.ListenAddr, baseURL(cfg))
		},
		MergeSettings: claudecode.MergeSettings,
		OwnedSettings: claudecode.OwnedSettings,
		HintAdvice:    claudecode.HintAdvice,
		ShellFunc:     claudecode.ShellFunc,
		TagsLaunches:  claudecode.TagsLaunches,
		SandboxOn: func(e *install.Env) []install.UserSetting {
			var out []install.UserSetting
			for _, f := range claudecode.SandboxOn(claudecode.SandboxPlaces{
				Home: e.Home, ConfigDir: e.Getenv("CLAUDE_CONFIG_DIR"), Dir: e.Dir, System: e.System, GOOS: e.GOOS,
			}) {
				out = append(out, install.UserSetting(f))
			}
			return out
		},
		NetworkNote: claudecode.NodeNote,
		HooksPath:   claudecode.HooksPath(),
		App: &install.AppSessions{
			Explain:  claudecode.AppHooksExplain,
			Question: claudecode.AppHooksQuestion,
			File: func(e *install.Env) string {
				return claudecode.AppSettingsFile(e.Home, e.Getenv("CLAUDE_CONFIG_DIR"))
			},
			Command: claudecode.AppHookLine,
			Add:     claudecode.AddAppHooks,
			Remove:  claudecode.RemoveAppHooks,
			Has:     claudecode.HasAppHooks,
			Owned:   claudecode.AppHooksView,
			Lines:   claudecode.AppHooksSnippet,
			Check:   claudecode.CheckAppHooks,
		},
		AppVersions: func(dir string) (lastSeen, lastTested string) {
			return lastAppVersion(dir), claudecode.TestedVersion
		},
		Routed: func(getenv func(string) string, cfg config.Config) string {
			return claudecode.Routed(getenv, baseURL(cfg))
		},
	}
}

// isHelp says whether args ask for the top-level help: the `help` command, or -h, -help
// or --help alone. All print the help text; the JSON usage line of spec 000 is gone, since
// structured logging is for the running gateway only (spec 024 AC10).
func isHelp(args []string) bool {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		return true
	}
	return len(args) > 0 && strings.TrimSpace(args[0]) == "help"
}

// printUsage writes a command's usage forms as plain text (spec 024 AC10).
func printUsage(w io.Writer, forms ...string) {
	for i, f := range forms {
		lead := "Usage: "
		if i > 0 {
			lead = "       "
		}
		_, _ = fmt.Fprintf(w, "%sgateway %s\n", lead, f)
	}
}

// isVersion says whether args ask for the version: --version, -version or `version`.
func isVersion(args []string) bool {
	return len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version")
}
