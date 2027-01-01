package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/capture"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/effects"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/install"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/launch"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/netproxy"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/protocols/anthropic"
	"github.com/brutally-honest/llm-gateway/internal/ratelimit"
	"github.com/brutally-honest/llm-gateway/internal/server"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// deps is everything run takes from the outside world, so tests can swap it.
type deps struct {
	args      []string
	lookupEnv func(string) (string, bool)
	stdout    io.Writer
	listen    func(network, addr string) (net.Listener, error)
	mount     []func(chi.Router) // test-only routes; nil in main
	// openStore opens the capture store in dir; nil means store.Open. Tests swap it
	// to hold up or break the store.
	openStore func(dir string, log *zap.Logger) (capture.Store, error)
	// stdin is what the install commands read answers from; installEnv replaces the real
	// machine in their tests (spec 023). Both nil for the gateway itself.
	stdin      io.Reader
	installEnv *install.Env
	// started is set by runGateway and called by serve once the gateway serves.
	started func()
	// getpid, now and sleep are the crash-loop backoff's clock and pid (spec 025 AC5);
	// nil means os.Getpid, time.Now and a timer that ctx cancels.
	getpid func() int
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration)
	// rateClock is the rate limiter's clock; nil means time.Now. Only tests set it, so a
	// window cannot roll over mid-test. Not the backoff's now above.
	rateClock func() time.Time
	// stderr is where `gateway export` logs, so its stdout stays the document; nil means
	// os.Stderr.
	stderr io.Writer
	// isTerminal says whether stdin is a terminal a person can answer on, for `gateway
	// prune`'s question; nil means a real check of the file. Tests set it.
	isTerminal func(io.Reader) bool
}

// errOut is d.stderr, or io.Discard when it is nil (main sets it to os.Stderr).
func (d deps) errOut() io.Writer {
	if d.stderr != nil {
		return d.stderr
	}
	return io.Discard
}

// registered is every protocol adapter and client profile the gateway runs with, in
// registration order. It is the one list: config's upstream keys and the mounted
// proxies both come from it, so a key and its adapter cannot drift. This package is
// the only one that imports an adapter or a profile.
func registered() ([]core.Adapter, []core.Profile) {
	return []core.Adapter{anthropic.Adapter{}}, []core.Profile{claudecode.Profile{}}
}

// costBooker is an adapter that prices its calls: its protocol's published price table
// and how to read its usage detail (spec 020).
type costBooker interface {
	CostBook() cost.Book
}

// registerCostBooks registers the price book of every adapter that has one, under the
// adapter's protocol name, before any view is built (research D9). An adapter with no
// book leaves its calls "no price".
func registerCostBooks() {
	adapters, _ := registered()
	for _, a := range adapters {
		if b, ok := a.(costBooker); ok {
			cost.Register(a.Name(), b.CostBook())
		}
	}
}

// upstreamSpecs is the upstreams.<name> block config expects for each adapter.
func upstreamSpecs(adapters []core.Adapter) []config.UpstreamSpec {
	specs := make([]config.UpstreamSpec, 0, len(adapters))
	for _, a := range adapters {
		specs = append(specs, config.UpstreamSpec{Name: a.Name(), DefaultBaseURL: a.DefaultBaseURL()})
	}
	return specs
}

// Exit codes.
const (
	exitOK      = 0
	exitRuntime = 1 // bind, serve or shutdown failed
	exitConfig  = 2 // bad flags or invalid config; nothing was bound
)

// loadConfig loads config from path, the default file and the environment, and logs
// one line on boot when it is invalid.
func loadConfig(boot *zap.Logger, path string, lookupEnv func(string) (string, bool),
	adapters []core.Adapter) (config.Config, config.Source, bool) {
	cfg, src, err := config.Load(config.Options{Path: path, DefaultPath: "config.yaml", LookupEnv: lookupEnv, Upstreams: upstreamSpecs(adapters)})
	if err != nil {
		var ce *config.Error
		if errors.As(err, &ce) {
			// Built from the error's fields, never err.Error() of a parser (ADR 0002).
			fields := []zap.Field{
				zap.String("key", ce.Key),
				zap.String("source", ce.Source),
				zap.String("reason", ce.Reason),
			}
			// Set only for a listener address off loopback (spec 022 research D4).
			if ce.Value != "" {
				fields = append(fields, zap.String("value", ce.Value))
			}
			if ce.Line > 0 {
				fields = append(fields, zap.Int("line", ce.Line))
			}
			boot.Error("invalid config", fields...)
		} else {
			boot.Error("invalid config")
		}
		return config.Config{}, config.Source{}, false
	}
	return cfg, src, true
}

// keepSetting is capture.keep_days as the loaded config has it, tied to the file it can be
// changed in.
func keepSetting(cfg config.Config, src config.Source, lookupEnv func(string) (string, bool), adapters []core.Adapter, log *zap.Logger) *keepdays.Setting {
	return keepdays.New(keepdays.Options{
		Path: src.File, Default: "config.yaml", Env: slices.Contains(src.EnvOverrides, keepdays.Key),
		Days: cfg.Capture.KeepDays, Load: keepdays.LoaderFor(lookupEnv, upstreamSpecs(adapters)), Log: log, Rest: keepRest,
	})
}

// captureDir is capture.dir, or the default location when it is unset. With neither
// it logs one invalid config line and returns false.
func captureDir(c config.Capture, lookupEnv func(string) (string, bool), log *zap.Logger) (string, bool) {
	if c.Dir != "" {
		return c.Dir, true
	}
	dir, ok := config.DefaultCaptureDir(lookupEnv)
	if !ok {
		// Neither an absolute XDG_DATA_HOME nor an absolute HOME: no default.
		log.Error("invalid config",
			zap.String("key", "capture.dir"),
			zap.String("source", "default"),
			zap.String("reason", reasonInvalidValue))
	}
	return dir, ok
}

// run starts the gateway and serves until ctx is cancelled. It returns the exit code.
func run(ctx context.Context, d deps) int {
	// Before anything else: a hook runs it for every event and waits for it.
	if len(d.args) > 0 && d.args[0] == claudecode.AppHookCommand {
		return runAppHook(d)
	}
	registerCostBooks()

	if len(d.args) > 0 && d.args[0] == "dump" {
		return runDump(d)
	}
	if len(d.args) > 0 && d.args[0] == "export" {
		return runExport(ctx, d)
	}
	if len(d.args) > 0 && d.args[0] == "prune" {
		return runPrune(ctx, d)
	}
	if len(d.args) > 0 && d.args[0] == "keep-days" {
		return runKeepDays(ctx, d)
	}
	if len(d.args) > 0 {
		if cmd := readCommand(d.args[0]); cmd != nil {
			return cmd(ctx, d)
		}
	}
	if len(d.args) > 0 && d.args[0] == "probe" {
		return runProbe(d)
	}
	if len(d.args) > 0 && d.args[0] == claudecode.LaunchCommand {
		return runLaunchSettings(d)
	}
	if len(d.args) > 0 && d.args[0] == "hooks" {
		return runHooks(d)
	}
	if isHelp(d.args) {
		return runHelp(d)
	}
	if isVersion(d.args) {
		_, _ = fmt.Fprintf(d.stdout, "gateway %s\n", install.ShownVersion(version))
		return exitOK
	}
	if len(d.args) > 0 {
		switch d.args[0] {
		case "install":
			return runInstall(d)
		case "uninstall":
			return runUninstall(d)
		case "doctor":
			return runDoctor(d)
		}
	}
	return runGateway(ctx, d)
}

// serve starts the gateway and serves until ctx is cancelled. It calls d.started, if
// set, once every listener serves; a return before that is a failed start.
func serve(ctx context.Context, d deps) int {
	started := time.Now()
	boot := logging.Bootstrap(d.stdout)
	flags, code, ok := parseServeFlags(d)
	if !ok {
		return code
	}

	adapters, profiles := registered()
	cfg, src, ok := loadConfig(boot, flags.configPath, d.lookupEnv, adapters)
	if !ok {
		return exitConfig
	}

	log := logging.New(d.stdout, cfg.LogLevel)
	protocols := make([]string, 0, len(adapters))
	for _, a := range adapters {
		protocols = append(protocols, a.Name())
	}
	metrics := observability.NewMetrics(install.ShownVersion(version), protocols...)
	tracing, flushTracing, ok := startTracing(cfg, log)
	if !ok {
		return exitConfig
	}
	// Deferred first, so it runs last: after capture has drained and ended the
	// capture spans, the spans still queued get a short flush.
	defer flushTracing()

	// The store opens before bind, so a gateway that can't capture never serves
	// (spec 002, Store: Startup).
	var capt *captureRun
	if cfg.Capture.Enabled {
		if !addrFreeForUpgrade(ctx, d, cfg, log) {
			return exitRuntime
		}
		var code int
		if capt, code = startCaptureWith(ctx, cfg.Capture, cfg.Hooks, cfg.UI.Enabled, cfg.Effects, viewSettings(cfg), flags.tokenFile, profiles, d, log, metrics); capt == nil {
			return code
		}
		capt.startPrune(capt.bgOr(ctx), keepSetting(cfg, src, d.lookupEnv, adapters, log), log)
	} else if cfg.UI.Enabled {
		log.Warn("ui is off because capture is disabled", zap.String("key", "capture.enabled"))
	}

	ln, uiLn, opts, code, ok := bindListeners(d, cfg, capt, log)
	if !ok {
		return code
	}

	hookSink, hookOn, stopHooks := newHookSink(cfg, profiles, capt, log)
	if !hookOn {
		defer hookSink.Close(context.Background()) // the early returns; Close is idempotent
	}
	hookHandler := hooks.NewHandler(hookSink, cfg.Capture.MaxBodyBytes, hookOn)
	if t := tracing.Tracer(); t != nil {
		opts = append(opts, core.WithTracer(t))
	}
	if capt.proxyOn() {
		// Upstream calls never loop back through the gateway's own proxy (spec 014 AC11).
		opts = append(opts, core.WithOwnProxies(cfg.Effects.Network.HTTPProxyAddr, cfg.Effects.Network.SocksProxyAddr))
	}
	registry := newRegistry(cfg, adapters, profiles, opts, log)
	// The adapters' prefixes first, then the test-only routes.
	mounts := append([]func(chi.Router){registry.Mount, hookHandler.Mount, identity.Mount(startToken(log, flags.tokenFile), cfg.ListenAddr)}, d.mount...)
	capt.observe(metrics, log)
	health := capt.health(started)
	if flags.tokenFile != "" {
		// The launches' settings files are in the token's folder; the ones a crash or a
		// closed terminal left behind go now, or at the next launch (spec 065).
		launch.Sweep(filepath.Join(filepath.Dir(flags.tokenFile), launch.DirName))
	}
	srv := server.NewWithHealth(log, metrics, health, mounts...)
	serveErr := logging.Go(log, "serve", func() error { return srv.Serve(ln) })

	uiSrv, uiErr := startUI(ctx, capt, uiLn, health, flags.uncapturedRuns, started, metrics, log)

	configSource := src.File
	if configSource == "" {
		configSource = "defaults"
	}
	log.Info("gateway started",
		zap.String("version", install.ShownVersion(version)),
		zap.String("addr", ln.Addr().String()),
		zap.String("config_source", configSource),
		zap.Strings("env_overrides", src.EnvOverrides),
	)
	if d.started != nil {
		d.started()
	}

	serveFailed, uiSrv := waitForStop(ctx, serveErr, uiErr, uiSrv, capt, log)
	return shutdownGateway(cfg, srv, uiSrv, capt, stopHooks, serveFailed, serveErr, log)
}

// serveFlags are the command-line options of the gateway process.
type serveFlags struct {
	configPath     string // -config: the config file (default ./config.yaml if present)
	uncapturedRuns string // -uncaptured-runs: the file of runs that missed the gateway
	tokenFile      string // -token-file: where the identity token is written at start
}

// parseServeFlags reads d.args. When ok is false the run ends with the returned exit
// code, after any help or error text is written.
func parseServeFlags(d deps) (flags serveFlags, code int, ok bool) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := fs.String("config", "", "path to the config file (default ./config.yaml if present)")
	// the file the shell function appends to when a run misses the gateway; install puts
	// it in the service's command line (spec 051 D9). Empty: the UI shows no count.
	uncapturedRuns := fs.String("uncaptured-runs", "", "file of runs that missed the gateway (set by gateway install)")
	// the file the gateway writes a fresh identity token to at each start, which the
	// claude function's `gateway probe` reads (spec 052 #29, ADR 0024). Empty: no token.
	tokenFile := fs.String("token-file", "", "file for the identity token written at start (set by gateway install)")
	switch err := fs.Parse(d.args); {
	case errors.Is(err, flag.ErrHelp):
		return flags, runHelp(d), false // -h with other flags; nothing is loaded or bound
	case err != nil:
		// A person typed this, so it is plain text, not a log line (spec 024 AC10). It goes
		// to the terminal only, never to the store.
		_, _ = fmt.Fprintf(d.stdout, "gateway: %v\n\n%s", err, helpText)
		return flags, exitConfig, false
	case fs.NArg() > 0:
		// The gateway takes no arguments; -config is the only way to name a file. The
		// argument itself can be anything, a path or a secret, so it is not echoed.
		_, _ = fmt.Fprintf(d.stdout, "gateway: unexpected argument (the gateway takes none; -config names the config file)\n\n%s", helpText)
		return flags, exitConfig, false
	}
	return serveFlags{configPath: *configPath, uncapturedRuns: *uncapturedRuns, tokenFile: *tokenFile}, exitOK, true
}

// startTracing starts tracing when the config turns it on and returns the function that
// flushes the queued spans. Tracing off gives a nil Tracing and a no-op flush. When ok
// is false the endpoint was invalid and the run ends with exitConfig.
func startTracing(cfg config.Config, log *zap.Logger) (tracing *observability.Tracing, flush func(), ok bool) {
	if !cfg.Tracing.Enabled {
		return nil, func() {}, true // nil tracing: tracing off (spec 021 AC12)
	}
	tracing, err := observability.StartTracing(cfg.Tracing.OTLPEndpoint, install.ShownVersion(version), log)
	if err != nil {
		log.Error("invalid config", zap.String("key", "tracing.otlp_endpoint"), zap.String("reason", reasonInvalidValue))
		return nil, nil, false
	}
	flush = func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), traceFlushTimeout)
		defer cancel()
		if err := tracing.Shutdown(flushCtx); err != nil {
			log.Warn("trace flush failed", zap.Error(err))
		}
	}
	log.Info("tracing on", zap.String("otlp_endpoint", cfg.Tracing.OTLPEndpoint.String()))
	return tracing, flush, true
}

// logBindFailed logs that the listener for config key could not bind. The error names
// the address, so only a fixed reason is logged.
func logBindFailed(log *zap.Logger, key string, err error) {
	reason := "bind failed"
	if errors.Is(err, syscall.EADDRINUSE) {
		reason = "address in use"
	}
	log.Error("cannot bind", zap.String("key", key), zap.String("reason", reason))
}

// addrFreeForUpgrade is false when the store is about to be upgraded and the gateway's address is
// taken: then another gateway runs, most likely on this store, and would lose the calls it gets
// meanwhile. The address is let go again, since nobody answers on it before the store is open.
func addrFreeForUpgrade(ctx context.Context, d deps, cfg config.Config, log *zap.Logger) bool {
	dir, ok := captureDir(cfg.Capture, d.lookupEnv, zap.NewNop())
	if !ok || !store.StartWrites(ctx, dir) {
		return true
	}
	ln, err := d.listen("tcp", cfg.ListenAddr)
	if err != nil {
		logBindFailed(log, "listen_addr", err)
		return false
	}
	_ = ln.Close()
	return true
}

// bindListeners binds the proxy, UI and capture-proxy listeners before anything serves,
// so a taken port stops the whole gateway, and builds the registry options that go with
// them (capture, rate limit). On failure the store is closed, the bound listeners are
// released and the run ends with the returned exit code.
func bindListeners(d deps, cfg config.Config, capt *captureRun, log *zap.Logger) (ln, uiLn net.Listener, opts []core.RegistryOption, code int, ok bool) {
	ln, err := d.listen("tcp", cfg.ListenAddr)
	if err != nil {
		// Nothing was served, so nothing was queued: the store just closes.
		_, _ = capt.close(context.Background())
		// The address is valid (config checked it), so this is the OS refusing.
		logBindFailed(log, "listen_addr", err)
		return nil, nil, nil, exitRuntime, false
	}

	opts = capt.options()
	if cfg.RateLimit.Enabled {
		limiter, err := ratelimit.New(cfg.RateLimit)
		if err != nil {
			_, _ = capt.close(context.Background())
			_ = ln.Close()
			log.Error("invalid config", zap.String("key", "ratelimit.strategy"), zap.String("reason", reasonInvalidValue))
			return nil, nil, nil, exitConfig, false
		}
		var rlOpts []ratelimit.Option
		if d.rateClock != nil {
			rlOpts = append(rlOpts, ratelimit.WithClock(d.rateClock))
		}
		opts = append(opts, core.WithGuard(func(a core.Adapter) func(http.Handler) http.Handler {
			return ratelimit.Middleware(limiter, a, log, rlOpts...)
		}))
	}
	// The UI binds before anything serves, so a taken port stops the proxy too (E17).
	if capt.hasUI() {
		uiLn, err = d.listen("tcp", cfg.UI.ListenAddr)
		if err != nil {
			_, _ = capt.close(context.Background())
			_ = ln.Close()
			logBindFailed(log, "ui.listen_addr", err)
			return nil, nil, nil, exitRuntime, false
		}
	}
	// The proxy listeners bind before anything serves too, so a taken port stops the
	// gateway with one line (spec 014, E14).
	// The gateway's own listeners, so traffic to them is not stored as effects (spec 024).
	own := []string{cfg.ListenAddr, ln.Addr().String()}
	if uiLn != nil {
		own = append(own, cfg.UI.ListenAddr, uiLn.Addr().String())
	}
	if code := capt.startProxy(cfg.Effects, d.listen, own, log); code != exitOK {
		_, _ = capt.close(context.Background())
		_ = ln.Close()
		if uiLn != nil {
			_ = uiLn.Close()
		}
		return nil, nil, nil, code, false
	}
	return ln, uiLn, opts, exitOK, true
}

// newHookSink returns the sink the hook route feeds, whether capture backs it, and the
// function that stops it at shutdown. The hook route is always mounted; with capture
// off it answers and counts only.
func newHookSink(cfg config.Config, profiles []core.Profile, capt *captureRun, log *zap.Logger) (sink *hooks.Sink, hookOn bool, stop func()) {
	sink, hookOn = capt.hookSink(), true
	stop = func() {} // capture on: the sink stops with capture
	if sink != nil {
		return sink, hookOn, stop
	}
	hookOn = false
	sink = hooks.NewSink(hookConfig(cfg.Hooks, profiles), nil, log)
	// No "capture stopped" line is written with capture off, so the hook counters
	// (capture_off above all) get a line of their own.
	stop = func() {
		sink.Close(context.Background())
		hc := sink.Counts()
		log.Info("hook ingest stopped",
			zap.Int64("hooks_queue_full", hc.QueueFull),
			zap.Int64("hooks_memory", hc.Memory),
			zap.Int64("hooks_oversize", hc.Oversize),
			zap.Int64("hooks_unreadable", hc.Unreadable),
			zap.Int64("hooks_capture_off", hc.CaptureOff),
			zap.Int64("hooks_not_json", hc.NotJSON),
			zap.Int64("hooks_store_failed", hc.StoreFailed),
		)
	}
	return sink, hookOn, stop
}

// newRegistry builds the proxy registry with every profile and adapter added.
func newRegistry(cfg config.Config, adapters []core.Adapter, profiles []core.Profile, opts []core.RegistryOption, log *zap.Logger) *core.Registry {
	registry := core.NewRegistry(log, opts...)
	for _, p := range profiles {
		registry.AddProfile(p)
	}
	for _, a := range adapters {
		registry.AddAdapter(a, cfg.Upstreams[a.Name()])
	}
	return registry
}

// startUI serves the UI on uiLn, when there is one. With the UI off both results are
// nil, and the nil error channel is never ready.
func startUI(ctx context.Context, capt *captureRun, uiLn net.Listener, health func() observability.Health, uncapturedRuns string, started time.Time, metrics *observability.Metrics, log *zap.Logger) (*http.Server, <-chan error) {
	if uiLn == nil {
		return nil, nil
	}
	deps := capt.uiDeps(ctx, uiLn.Addr().String(), log)
	deps.Health = health
	deps.UncapturedRuns = uncapturedRuns
	uiSrv := &http.Server{
		Handler:           ui.Handler(deps),
		ReadHeaderTimeout: 10 * time.Second,
	}
	// Spec 030: the UI serves as soon as it binds. Its sessions and views come from the
	// on-disk cache or are built on demand; a background pass builds what is missing.
	uiErr := logging.Go(log, "ui_serve", func() error {
		warm := time.Since(started)
		metrics.Warmup(warm)
		log.Info("ui ready", zap.Int64("warm_ms", warm.Milliseconds()))
		logging.Go(log, "ui_prefill", func() error { ui.Prefill(deps.Ctx, deps); return nil })
		logging.Go(log, "ui_warm_calls", func() error { ui.WarmCalls(deps.Ctx, deps, 3*time.Second); return nil })
		return uiSrv.Serve(uiLn)
	})
	log.Info("ui started", zap.String("addr", uiLn.Addr().String()))
	return uiSrv, uiErr
}

// waitForStop blocks until ctx ends or the proxy server fails, and reports whether it
// failed. A UI failure is logged and the UI dropped (the returned UI server is then
// nil) while the proxy keeps running.
func waitForStop(ctx context.Context, serveErr, uiErr <-chan error, uiSrv *http.Server, capt *captureRun, log *zap.Logger) (serveFailed bool, _ *http.Server) {
	for {
		select {
		case <-ctx.Done():
			return false, uiSrv
		case err := <-serveErr:
			// Spec 052 AC27: the stop below is the signal path's, so in-flight calls get
			// the grace period and a gateway_shutdown record, and the shutdown metrics
			// are written. The exit stays an error exit.
			log.Error("serve failed", zap.Error(err))
			return true, uiSrv
		case err := <-uiErr:
			// The UI never fails proxying or capture: only the UI stops. Closing the hub
			// makes later commits a no-op; the reader closes with capture at shutdown.
			log.Error("ui serve failed; the ui is off, the proxy keeps running", zap.Error(err))
			if capt != nil && capt.hub != nil {
				capt.hub.Close()
			}
			_ = uiSrv.Close()
			uiSrv, uiErr = nil, nil
		}
	}
}

// shutdownGateway stops everything in order and returns the exit code: tunnels are cut,
// the proxy and UI stop, in-flight calls get the grace period, then capture drains.
func shutdownGateway(cfg config.Config, srv *server.Server, uiSrv *http.Server, capt *captureRun, stopHooks func(), serveFailed bool, serveErr <-chan error, log *zap.Logger) int {
	// Spec 019: nothing new is accepted, and what never ends by itself ends now: the
	// proxy's tunnels are cut (stored as closed early) and the UI's live streams close.
	// Only in-flight model calls get the grace period (shutdown_timeout).
	log.Info("shutting down", zap.Duration("grace", cfg.ShutdownTimeout))
	stopStart := time.Now()
	tunnelsCut := capt.openTunnels()
	// ctx is already cancelled, so the grace period needs a fresh context. The server
	// stops accepting first, and shuts down before capture, so exchanges that end while
	// it waits for in-flight streams are still queued.
	graceCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	apiDone := logging.Go(log, "api_shutdown", func() error { return srv.Shutdown(graceCtx) })
	capt.cutProxy()
	uiCtx, uiCancel := context.WithTimeout(context.Background(), uiStopTimeout)
	uiFailed := !stopUI(uiCtx, uiSrv, capt, log)
	uiCancel()
	if err := <-apiDone; err != nil {
		// The calls still running now are the ones the stop cuts (spec 021 AC7).
		callsCut := srv.InFlight()
		if errors.Is(err, context.DeadlineExceeded) {
			// in_flight counts handlers still running, not open connections.
			log.Error("shutdown timed out", zap.Int64("in_flight", callsCut))
		} else {
			log.Error("shutdown failed", zap.Error(err))
		}
		// The calls still running are cut with a cause, so each is captured as cut by
		// the gateway (gateway_error gateway_shutdown); their handlers get a moment to
		// hand the capture over before the connections close.
		srv.Cancel(core.ErrShutdown)
		cutCtx, cutCancel := context.WithTimeout(context.Background(), cutWait)
		srv.WaitIdle(cutCtx)
		cutCancel()
		_ = srv.Close() // cut what is left; its error adds nothing to the exit code
		drainCtx, drainCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer drainCancel()
		capt.stop(drainCtx, log)
		stopHooks()
		capt.recordShutdown(stopStart, callsCut, tunnelsCut, log)
		return exitRuntime
	}
	// Capture drains on a budget of its own, as long again as the grace period, never
	// what the grace period left over.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer drainCancel()
	capt.stop(drainCtx, log)
	stopHooks()
	capt.recordShutdown(stopStart, 0, tunnelsCut, log)
	if serveFailed {
		return exitRuntime // already logged where the failure arrived
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("serve failed", zap.Error(err))
		return exitRuntime
	}
	if uiFailed {
		return exitRuntime
	}
	log.Info("gateway stopped")
	return exitOK
}

// stopUI closes the hub, so open live streams end, then shuts the UI server down,
// cutting what still runs when ctx ends. It reports false when the shutdown failed.
func stopUI(ctx context.Context, srv *http.Server, capt *captureRun, log *zap.Logger) bool {
	if capt != nil && capt.hub != nil {
		capt.hub.Close()
	}
	if srv == nil {
		return true
	}
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
		if errors.Is(err, context.DeadlineExceeded) {
			// A UI read still running when the stop's budget ends is cut: the UI only
			// reads, so nothing is lost (spec 019).
			log.Warn("ui requests cut at shutdown")
			return true
		}
		log.Error("ui shutdown failed", zap.Error(err))
		return false
	}
	return true
}

// The shutdown budgets besides the grace period (spec 019, research D-entries): the UI
// server's stop once its streams are closed, and the wait for cut calls' handlers to
// hand their capture over. Capture's drain gets a fresh shutdown_timeout of its own.
const (
	uiStopTimeout = 2 * time.Second
	cutWait       = 2 * time.Second
	// uiWorkTimeout bounds the wait for the UI's background work at close, after capture
	// has drained. It is separate from the drain's budget on purpose (spec 047 D16).
	uiWorkTimeout = 5 * time.Second
	// traceFlushTimeout bounds the last span export at exit (spec 021): a collector that
	// is down must not hold the stop open.
	traceFlushTimeout = 2 * time.Second
)

// reasonInvalidValue is config's reason for a value it can't use (ADR 0002).
const reasonInvalidValue = "invalid value"

// captureRun is capture while the gateway runs: the store, the sink draining into
// it, and the memory budget the proxies reserve from. A nil *captureRun is capture
// off, and every method is a no-op on it.
type captureRun struct {
	store        capture.Store
	sink         *capture.Sink
	hooks        *hooks.Sink // nil when the store cannot save hook events
	budget       *core.Budget
	maxBodyBytes int64
	// reader and hub are set only when the UI is on.
	reader *store.Reader
	hub    *ui.Hub
	// timelines is the one timeline cache the hub and the UI handler share, so the
	// process holds a single set of builds under a single byte budget.
	timelines *ui.TimelineCache
	views     *ui.ViewCache
	// digests is the one digest cache they share, for the same reason.
	digests *ui.DigestCache
	// disk is the on-disk view cache; nil when it is off for this run.
	disk *ui.DiskCache
	// effects is the effect sensors; nil when effects are off (spec 014, E15).
	effects *effectsRun
	// files reads the session files of sessions whose calls do not come through the proxy; nil
	// when the store is not a *store.Store.
	files *sessionfile.Reader
	// unwatched reads the checkpoint runner's folders marked too big to watch (spec 052).
	unwatched *runnerRef
	// view is what session views are built with, for the UI and its caches.
	view ui.ViewSettings
	// stopBG cancels the context the UI's background work (builds, view jobs, the hub's
	// goroutines, the prefill pass, the disk cache writer) runs on; it is nil with the UI
	// off. close cancels it first, drains capture, then waits for that work before it
	// closes the reader.
	stopBG context.CancelFunc
	// bg is the context that work runs on: the child stopBG cancels. It is nil with the
	// UI off, and in a run built without startCaptureWith.
	bg context.Context
	// uiBudget and uiHold are test seams: uiBudget replaces uiWorkTimeout when set, and
	// uiHold, when set, runs with the UI waits as one more piece of UI work.
	uiBudget time.Duration
	uiHold   func(ctx context.Context)
	// dir is the capture directory, where a stop leaves its record (spec 021).
	dir string
	// metrics is the gateway's own metrics; nil in tests that leave them out.
	metrics *observability.Metrics
	// pruner is the one cleanup runner the UI route and the schedule share (spec 061); nil
	// when the store is not a *store.Store, as in tests that wrap it.
	pruner *ui.Pruner
	// keep is how long data is kept; nil until startPrune, and when there is no pruner.
	keep      *keepdays.Setting
	keepStore string // keepdays.PathID of the store folder at the start
	// pruneStop, pruneDone and keepDone are the cancel and the ends of the schedule and of the
	// watch over keep_days; nil when there is no pruner. close stops them before the store
	// closes under them.
	pruneStop context.CancelFunc
	pruneDone <-chan error
	keepDone  <-chan error
	// indexStop and indexDone are the cancel and the end of the background indexing of
	// calls stored before the upgrade (spec 061 D27); nil when there is no pruner.
	indexStop context.CancelFunc
	indexDone <-chan error
	// convertStop and convertDone are the same for the conversion of old request bodies (spec 078).
	convertStop context.CancelFunc
	convertDone <-chan error
}

// indexDelay is how long after start the gateway begins indexing the calls it stored
// before the upgrade to spec 061: after its start and its health check, so neither waits
// on it. A variable so a test can shorten it.
var indexDelay = 10 * time.Second

// startIndex indexes, in the background and in short transactions, the calls stored before
// the upgrade, so the first cleanup's estimate is right and it need not do it itself. It
// stops with ctx; whatever is left, the next start or cleanup does.
func (c *captureRun) startIndex(ctx context.Context, log *zap.Logger) {
	if c == nil || c.pruner == nil {
		return
	}
	ctx, c.indexStop = context.WithCancel(ctx)
	c.indexDone = logging.Go(log, "store_index", func() error {
		timer := time.NewTimer(indexDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		start := time.Now()
		n, err := c.pruner.Store.IndexLegacy(ctx)
		switch {
		case errors.Is(err, context.Canceled):
			log.Info("store indexing stopped at shutdown; the next start finishes it", zap.Int("calls", n))
		case err != nil:
			log.Warn("store indexing failed; the next start or cleanup finishes it", zap.Int("calls", n), zap.Error(err))
		case n > 0:
			log.Info("store indexed the calls stored before the upgrade", zap.Int("calls", n),
				zap.Duration("duration", time.Since(start)))
		}
		return nil
	})
}

// convertDelay is how long after start the gateway begins to make the request bodies stored
// before the upgrade to spec 078 smaller: after the indexing began and the page was built. A
// variable so a test can shorten it.
var convertDelay = 45 * time.Second

// convertRetry is how long it waits to go on after an error.
var convertRetry = time.Hour

// startConvert converts, in the background and one body at a time, the request bodies stored
// before the upgrade. It stops with ctx; the next start goes on.
func (c *captureRun) startConvert(ctx context.Context, log *zap.Logger) {
	if c == nil || c.pruner == nil {
		return
	}
	ctx, c.convertStop = context.WithCancel(ctx)
	c.convertDone = logging.Go(log, "store_convert", func() error {
		for wait := convertDelay; pause(ctx, wait); wait = convertRetry {
			res, err := c.pruner.Store.ConvertBodies(ctx)
			done := []zap.Field{zap.Int("converted", res.Converted), zap.Int("left_whole", res.Whole), zap.Int("left_for_later", res.Skipped),
				zap.Int64("bytes_before", res.Before), zap.Int64("bytes_after", res.After), zap.Duration("duration", res.Duration)}
			if err != nil && ctx.Err() == nil {
				log.Warn("making older calls smaller stopped; it goes on in an hour", append(done, zap.Error(err))...)
				continue
			}
			if res.Converted+res.Whole+res.Skipped > 0 {
				msg := "older calls were made smaller"
				if err != nil {
					msg = "making older calls smaller stopped at shutdown; the next start goes on"
				}
				log.Info(msg, done...)
			}
			return nil
		}
		return nil
	})
}

// The schedule of capture.keep_days (spec 061 AC17): the first cleanup one minute after
// start, so a gateway that is restarted often does not clean on every start, then every
// 24 hours: a cleanup that deletes makes the UI caches rebuild once, so it should be rare.
// Variables so a test can shorten them.
var (
	pruneFirstDelay = time.Minute
	pruneEvery      = 24 * time.Hour
)

// keepPoll is how often the gateway looks whether the config file has a new keep_days, and
// whether the daily cleanup is due. A variable so a test can shorten it.
var keepPoll = 15 * time.Second

// keepRest is how long a change by hand must stay the same before it counts (D6), and
// keepTries how often a due cleanup waits one more keepPoll for a file that is no answer.
var keepRest = keepdays.RestFor

const keepTries = 4

// startPrune starts the scheduled cleanup and the watch over capture.keep_days, until ctx
// ends or close stops them. The schedule always runs: the number can change while the
// gateway runs, and with data kept forever a due time only passes (spec 075).
func (c *captureRun) startPrune(ctx context.Context, keep *keepdays.Setting, log *zap.Logger) {
	if c == nil {
		return
	}
	if c.pruner == nil {
		if keep.Days() > 0 {
			log.Warn("capture.keep_days is set but this store cannot be cleaned up", zap.String("key", keepdays.Key))
		}
		return
	}
	c.keep = keep
	ctx, c.pruneStop = context.WithCancel(ctx)
	c.keepStore = keepdays.PathID(c.dir) // the store that is open, wherever the path leads later
	next := wallNow().Add(pruneFirstDelay)
	guard := newClockGuard(wallNow())
	keep.SetNext(next)
	// The watch goes on during a cleanup, which can take minutes.
	c.keepDone = logging.Go(log, "keep_days_watch", func() error {
		for pause(ctx, keepPoll) {
			keep.Refresh()
		}
		return nil
	})
	c.pruneDone = logging.Go(log, "prune_schedule", func() error {
		// The wall clock, looked at every keepPoll: a timer stands still while a laptop
		// sleeps, and the time shown to the person would be wrong (D9). A clock that was set
		// ahead is not believed at once (D25).
		tries := 0
		for pause(ctx, min(keepPoll, max(0, next.Sub(wallNow())))) {
			now := wallNow()
			if next.Sub(now) > pruneEvery { // the clock was set back
				next = now.Add(pruneEvery)
				keep.SetNext(next)
			}
			wait := guard.wait(now, pruneEvery)
			if now.Before(next) {
				continue
			}
			if wait > 0 { // every session would look old
				next = now.Add(wait)
				keep.SetNext(next)
				if keep.Days() > 0 {
					log.Warn("scheduled cleanup waits: the computer's clock jumped ahead", zap.Time("next_cleanup", next))
				}
				continue
			}
			// A file that is no answer now may be one that is being saved: look again a few
			// times, then the last good number counts (R2).
			if tries < keepTries && keep.Doubt() {
				tries++
				next = now.Add(keepPoll)
				keep.SetNext(next)
				continue
			}
			tries = 0
			next = now.Add(pruneEvery)
			keep.SetNext(next)
			c.pruneOnce(ctx, keep, now, log)
		}
		return nil
	})
}

// wallNow is now without the monotonic clock. A variable so a test can set the clock.
var wallNow = func() time.Time { return time.Now().Round(0) }

// pause waits for d; false when ctx ended.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

// pruneOnce is one scheduled cleanup, by the number the config file has right now; none when
// data is kept forever. What it deleted goes to the log at info, a failure at warn. A cleanup
// another caller is running is not a failure: this one is skipped and the next day tries again.
func (c *captureRun) pruneOnce(ctx context.Context, keep *keepdays.Setting, now time.Time, log *zap.Logger) {
	var held *ui.Reservation
	var keepDays int
	keep.BeforeRun(func(days int) {
		var err error
		if held, err = c.pruner.Reserve(ui.SourceSchedule); err != nil {
			log.Info("scheduled cleanup skipped, a cleanup is already running")
			return
		}
		keepDays = days
	})
	if held == nil {
		return
	}
	cutoff, err := store.PruneCutoff(now, keepDays)
	if err != nil {
		held.Release()
		log.Warn("scheduled cleanup not run", zap.String("key", keepdays.Key), zap.Error(err))
		return
	}
	res, err := held.Run(ctx, cutoff)
	switch {
	case errors.Is(err, store.ErrPruneRunning):
		log.Info("scheduled cleanup skipped, a cleanup is already running")
	case errors.Is(err, context.Canceled):
		log.Info("scheduled cleanup stopped at shutdown; the next run finishes the rest", zap.Int("sessions", res.Sessions))
	case err != nil:
		log.Warn("scheduled cleanup failed; the next run finishes the rest", zap.Error(err))
	default:
		log.Info("scheduled cleanup done",
			zap.Int("keep_days", keepDays),
			zap.Int("sessions", res.Sessions),
			zap.Int("calls", res.Exchanges),
			zap.Int("hook_events", res.HookEvents),
			zap.Int("effects", res.Effects),
			zap.Int64("blob_bytes_freed", res.BlobBytes),
			zap.Duration("duration", res.Duration))
	}
}

// keepHealth is what /healthz says about how long data is kept.
func (c *captureRun) keepHealth() *observability.Keep {
	if c.keep == nil {
		return nil
	}
	days, source, next := c.keep.Brief()
	k := &observability.Keep{Days: days, Source: source, Store: c.keepStore, File: c.keep.FileID()}
	if !next.IsZero() {
		next = next.UTC()
		k.NextCleanup = &next
	}
	return k
}

// convertHealth is what /healthz says about making older calls smaller.
func (c *captureRun) convertHealth() *observability.Convert {
	if c.pruner == nil {
		return nil
	}
	p := c.pruner.Store.ConvertProgress()
	return &observability.Convert{Running: p.Running, Done: p.Done, Total: p.Total, Waiting: p.Waiting, Store: c.keepStore}
}

// waitPrune waits for the schedule and for a cleanup the page started to end, after close
// cancelled them; a cleanup in hand stops between its transactions, so the wait is short,
// and bounded all the same.
func (c *captureRun) waitPrune() {
	for _, done := range []<-chan error{c.pruneDone, c.keepDone} {
		if done != nil {
			select {
			case <-done:
			case <-time.After(uiWorkTimeout):
			}
		}
	}
	if c.pruner != nil {
		c.pruner.Wait(uiWorkTimeout)
	}
}

// hookSink is the hook sink, or nil with capture off or a store that cannot save hooks.
func (c *captureRun) hookSink() *hooks.Sink {
	if c == nil {
		return nil
	}
	return c.hooks
}

// hookConfig sizes the hook sink and finds a client's mapper through its profile.
func hookConfig(h config.Hooks, profiles []core.Profile) hooks.Config {
	return hooks.Config{
		QueueSize: h.QueueSize, Workers: h.Workers, MemoryLimit: h.MemoryLimit,
		Mappers: func(client string) core.HarnessMapper {
			for _, p := range profiles {
				if p.Name() == client {
					if m, ok := p.(core.HarnessMapper); ok {
						return m
					}
				}
			}
			return nil
		},
	}
}

// hasUI reports whether the UI is on for this run.
func (c *captureRun) hasUI() bool { return c != nil && c.hub != nil }

// bgOr is the context the UI's background work runs on, or ctx when there is none.
func (c *captureRun) bgOr(ctx context.Context) context.Context {
	if c.bg != nil {
		return c.bg
	}
	return ctx
}

// uiDeps is what the UI handler is built from.
func (c *captureRun) uiDeps(ctx context.Context, addr string, log *zap.Logger) ui.Deps {
	return ui.Deps{
		Addr: addr, Log: log, Reader: c.reader, Hub: c.hub,
		Rules: c.view.Rules, Unwatched: c.unwatched.unwatched, Ctx: c.bgOr(ctx), Timelines: c.timelines, Digests: c.digests, Views: c.views, Disk: c.disk,
		Calls:           ui.NewCallMemo(), // one for the handler and WarmCalls
		AttributionSkew: c.view.Skew, Secrets: c.view.Secrets, Accounts: c.view.Accounts, OrgLabel: c.view.OrgLabel, Metrics: c.metrics, Pruner: c.pruner, Keep: c.keep,
	}
}

// startCapture resolves capture.dir, opens the store and starts the sink. On failure
// it logs one line and returns nil and the exit code.
func startCapture(ctx context.Context, c config.Capture, h config.Hooks, withUI bool, profiles []core.Profile, d deps, log *zap.Logger) (*captureRun, int) {
	return startCaptureWith(ctx, c, h, withUI, config.Effects{}, viewSettings(config.Config{}), "", profiles, d, log, nil)
}

// startCaptureWith is startCapture with the effect sensors of e hanging off the hook sink.
func startCaptureWith(ctx context.Context, c config.Capture, h config.Hooks, withUI bool, e config.Effects, view ui.ViewSettings, tokenFile string, profiles []core.Profile, d deps, log *zap.Logger, m *observability.Metrics) (*captureRun, int) {
	dir, ok := captureDir(c, d.lookupEnv, log)
	if !ok {
		return nil, exitConfig
	}
	open := d.openStore
	if open == nil {
		open = func(dir string, log *zap.Logger) (capture.Store, error) {
			return store.OpenWith(ctx, dir, log, store.OpenOptions{})
		}
	}
	st, err := open(dir, log)
	if err != nil {
		// The error can carry driver text, so only the path and a fixed reason are
		// logged.
		log.Error("cannot open store",
			zap.String("key", "capture.dir"),
			zap.String("path", dir),
			zap.String("reason", storeOpenReason(err)))
		return nil, exitRuntime
	}
	cfg := capture.Config{QueueSize: c.QueueSize, Workers: c.Workers, DecodeLimit: c.MaxBodyBytes, Metrics: m}
	var reader *store.Reader
	var hub *ui.Hub
	ref := &runnerRef{} // the hub is built before the runner; the ref lets it read the runner later
	var timelines *ui.TimelineCache
	var digests *ui.DigestCache
	var views *ui.ViewCache
	var disk *ui.DiskCache
	var stopBG context.CancelFunc
	if withUI {
		// The store exists now (E2), so the read-only view can open on it.
		if reader, err = store.OpenReader(dir); err != nil {
			_ = st.Close()
			log.Error("cannot open store reader",
				zap.String("key", "capture.dir"),
				zap.String("path", dir),
				zap.String("reason", storeOpenReason(err)))
			return nil, exitRuntime
		}
		// The UI's background work runs on its own child of ctx, so close can cancel and
		// wait for it whatever ended the run.
		ctx, stopBG = context.WithCancel(ctx)
		// The persistent cache hashes the executable (tens of ms) before the UI serves; if
		// that or the store check fails, the UI runs from memory alone.
		if disk, err = ui.OpenDiskCache(ctx, dir, version, view, reader, log, m); err != nil {
			log.Warn("ui view cache is off for this run", zap.Error(err))
			disk = nil
		}
		timelines = ui.NewTimelineCache(ctx, log)
		digests = ui.NewDigestCache(ctx, log).WithDisk(disk)
		views = ui.NewViewCache()
		hub = ui.NewHub(ui.Deps{Ctx: ctx, Log: log, Reader: reader, Rules: view.Rules, Timelines: timelines, Digests: digests,
			Views: views, Disk: disk, AttributionSkew: view.Skew, Secrets: view.Secrets, Accounts: view.Accounts, OrgLabel: view.OrgLabel, Metrics: m, Unwatched: ref.unwatched})
		cfg.OnCommit = hub.Publish
	}
	sink := capture.NewSink(cfg, st, log)
	var hookSink *hooks.Sink
	var eff *effectsRun
	var files *sessionfile.Reader
	if hs, ok := st.(hooks.Store); ok {
		hcfg := hookConfig(h, profiles)
		var onStored []func(hooks.HookStored)
		if hub != nil {
			// A stored hook event reaches the open web UI streams (AC26).
			onStored = append(onStored, func(s hooks.HookStored) { hub.PublishHook(s.Principal, s.Client, s.SessionKey) })
		}
		eff = startEffects(e, st, hub, profiles, log)
		if eff != nil {
			ref.runner.Store(eff.runner)
		}
		onStored = append(onStored, eff.callbacks()...)
		if real, ok := st.(*store.Store); ok {
			rec := newAppRecording(tokenFile, log)
			hcfg.Wanted = func(string) (time.Time, bool) { return rec.wanted() }
			files = startSessionFiles(real, sessionRoots(view.Accounts, d.lookupEnv), rec, cfg.OnCommit, log)
			onStored = append(onStored, readSessionFile(files))
		}
		if len(onStored) > 0 {
			hcfg.OnStored = func(s hooks.HookStored) {
				for _, f := range onStored {
					f(s)
				}
			}
		}
		hookSink = hooks.NewSink(hcfg, hs, log)
	}
	// One runner for the UI route and the schedule, so they share the store's one-cleanup lock.
	var pruner *ui.Pruner
	if real, ok := st.(*store.Store); ok {
		pruner = &ui.Pruner{Store: real, Dir: dir, Log: log}
		if hub != nil {
			// Open pages reload at once after a run in this process, not at the next poll.
			pruner.Ran = hub.NotePruned
		}
	}
	run := &captureRun{
		store: st, sink: sink, hooks: hookSink, budget: core.NewBudget(c.MemoryLimit), maxBodyBytes: c.MaxBodyBytes,
		reader: reader, hub: hub, timelines: timelines, views: views, digests: digests, disk: disk, effects: eff, files: files, unwatched: ref,
		view: view, dir: dir, metrics: m, stopBG: stopBG, bg: ctx, pruner: pruner,
	}
	run.startIndex(ctx, log)
	run.startConvert(ctx, log)
	return run, exitOK
}

// effectsStore is what the effect sensors save through.
type effectsStore interface {
	effects.EffectStore
	effects.CheckpointStore
}

// effectsRun is the effect sensors while the gateway runs. A nil *effectsRun is effects
// off, and every method is a no-op on it.
type effectsRun struct {
	reads  *effects.Reads
	runner *effects.Runner
	saved  effects.Saved
	store  effectsStore
	// launches links a tagged connection to its own session (spec 065).
	launches *launch.Tracker
	// proxy and rec are set once the proxy listeners are bound; nil with the network
	// sensor off.
	proxy *netproxy.Proxy
	rec   *netproxy.Recorder
}

// startEffects starts the effect sensors that hang off stored hook events (spec 014); nil
// when effects are off (E15) or the store cannot hold them.
func startEffects(e config.Effects, st capture.Store, hub *ui.Hub, profiles []core.Profile, log *zap.Logger) *effectsRun {
	es, ok := st.(effectsStore)
	if !e.Enabled || !ok {
		return nil
	}
	saved := func(principal, client, key string) {
		if hub != nil {
			hub.PublishEffects(principal, client, key)
		}
	}
	rules := effectRules(profiles)
	run := &effectsRun{
		reads:  effects.NewReads(es, rules, saved, log),
		runner: effects.NewRunner(e, es, rules, saved, log),
		saved:  saved,
		store:  es,

		launches: launch.NewTracker(launch.Wait),
	}
	run.runner.Start()
	return run
}

// callbacks are the sensors' hook callbacks.
func (e *effectsRun) callbacks() []func(hooks.HookStored) {
	if e == nil {
		return nil
	}
	return []func(hooks.HookStored){e.reads.OnStored, e.runner.OnStored, e.noteLaunch}
}

// noteLaunch tells the launches which session a stored hook event's launch is in.
func (e *effectsRun) noteLaunch(h hooks.HookStored) {
	e.launches.Seen(h.Launch, store.SessionIdent{Principal: h.Principal, Client: h.Client, Key: h.SessionKey}, h.At)
}

// claim is a proxied connection's own word for its session, by its proxy user name; nil when
// that is not a launch id.
func (e *effectsRun) claim(user string) netproxy.Claim {
	if c := e.launches.Open(user); c != nil {
		return c
	}
	return nil
}

// startProxy binds the HTTP proxy listener and, when set, the SOCKS5 one, then serves
// them; it links each connection to its launch's session (spec 065), else to the runner's
// one active session (AC10). With effects or the network sensor off it does nothing. A bind
// failure logs one line and closes what was bound. Connections to own (the API and UI
// listeners) or to the proxies themselves are forwarded but not recorded (spec 024 AC4).
func (c *captureRun) startProxy(e config.Effects, listen func(network, addr string) (net.Listener, error), own []string, log *zap.Logger) int {
	if c == nil || c.effects == nil || !e.Network.Enabled {
		return exitOK
	}
	type bound struct {
		key string
		ln  net.Listener
	}
	var lns []bound
	for _, l := range []struct{ key, addr string }{
		{"effects.network.http_proxy_addr", e.Network.HTTPProxyAddr},
		{"effects.network.socks_proxy_addr", e.Network.SocksProxyAddr},
	} {
		if l.addr == "" {
			continue
		}
		ln, err := listen("tcp", l.addr)
		if err != nil {
			for _, b := range lns {
				_ = b.ln.Close()
			}
			reason := "bind failed"
			if errors.Is(err, syscall.EADDRINUSE) {
				reason = "address in use"
			}
			log.Error("cannot bind", zap.String("key", l.key), zap.String("reason", reason))
			return exitRuntime
		}
		lns = append(lns, bound{l.key, ln})
	}
	run := c.effects
	run.rec = netproxy.NewRecorder(run.store, run.runner.ActiveSession, netproxy.Saved(run.saved), log)
	for _, b := range lns {
		own = append(own, b.ln.Addr().String())
	}
	own = append(own, e.Network.HTTPProxyAddr, e.Network.SocksProxyAddr)
	run.rec.SkipTargets(own...)
	run.proxy = netproxy.New(run.rec, log)
	run.proxy.SetClaims(run.claim)
	for _, b := range lns {
		if b.key == "effects.network.http_proxy_addr" {
			run.proxy.ListenHTTP(b.ln)
		} else {
			run.proxy.ListenSOCKS(b.ln)
		}
		log.Info("proxy listener started", zap.String("key", b.key), zap.String("addr", b.ln.Addr().String()))
	}
	return exitOK
}

// cut closes the proxy listeners and cuts every open tunnel at once, stored as closed
// early (spec 019): a tunnel never ends by itself, so waiting for it only delays the stop.
func (e *effectsRun) cut() {
	if e == nil || e.proxy == nil {
		return
	}
	now, cancel := context.WithCancel(context.Background())
	cancel()
	e.proxy.Shutdown(now)
}

// cutProxy is cut on the capture's effects; a no-op with capture or the proxy off.
func (c *captureRun) cutProxy() {
	if c == nil {
		return
	}
	c.effects.cut()
}

// close stops the proxy listeners (open tunnels are stored as closed early once ctx
// ends), drains the network recorder, then stops the checkpoint runner.
func (e *effectsRun) close(ctx context.Context) {
	if e == nil {
		return
	}
	if e.proxy != nil {
		e.proxy.Shutdown(ctx)
		e.launches.Close() // the connections still waiting for a session are recorded now
		e.rec.Close(ctx)
	}
	e.runner.Close(ctx)
}

// observe registers the metrics read from capture's parts when scraped (spec 021): the
// queue, the drops, the open tunnels and UI streams, and the previous stop's record.
// With capture off there are none (E1).
func (c *captureRun) observe(m *observability.Metrics, log *zap.Logger) {
	if c == nil || m == nil {
		return
	}
	m.GaugeFunc("gateway_capture_queue_depth", "Exchanges waiting in the capture queue.",
		func() float64 { return float64(c.sink.QueueDepth()) })
	m.GaugeFunc("gateway_capture_worker_bytes", "Joined body bytes the capture workers hold now; their reservation stays in the memory budget until the exchange is stored.",
		func() float64 { return float64(c.sink.WorkerBytes()) })
	m.GaugeFunc("gateway_capture_queue_capacity", "The capture queue's size, capture.queue_size.",
		func() float64 { return float64(c.sink.QueueCapacity()) })
	m.CounterFunc("gateway_capture_dropped_total", "Exchanges dropped from capture, by reason.",
		map[string]string{"reason": "queue_full"}, func() float64 { return float64(c.sink.Counts().DroppedQueueFull) })
	m.CounterFunc("gateway_capture_dropped_total", "Exchanges dropped from capture, by reason.",
		map[string]string{"reason": "memory"}, func() float64 { return float64(c.budget.Dropped()) })
	// Spec 045 (D8): every loss is a counter read from the same atomics health reads.
	const hookHelp = "Hook events dropped before storage, by reason."
	if hs := c.hooks; hs != nil {
		for reason, read := range map[string]func(hooks.Counts) int64{
			"queue_full": func(h hooks.Counts) int64 { return h.QueueFull },
			"memory":     func(h hooks.Counts) int64 { return h.Memory },
			"oversize":   func(h hooks.Counts) int64 { return h.Oversize },
			"unreadable": func(h hooks.Counts) int64 { return h.Unreadable },
		} {
			m.CounterFunc("gateway_hook_events_dropped_total", hookHelp,
				map[string]string{"reason": reason}, func() float64 { return float64(read(hs.Counts())) })
		}
	}
	m.CounterFunc("gateway_store_write_failures_total", "Data writes the store failed.",
		nil, func() float64 { return float64(c.storeFailures().Writes) })
	m.CounterFunc("gateway_blob_write_failures_total", "Blob files the store could not write.",
		nil, func() float64 { return float64(c.storeFailures().BlobWrites) })
	if c.proxyOn() {
		proxy := c.effects.proxy
		m.CounterFunc("gateway_capture_dropped_total", "Exchanges dropped from capture, by reason.",
			map[string]string{"reason": "effects"}, func() float64 { return float64(c.effects.proxyCounts().Dropped) })
		m.GaugeFunc("gateway_proxy_tunnels_open", "Open tunnels and forwarded requests on the proxy listeners.",
			func() float64 { return float64(proxy.Open()) })
	}
	if c.hub != nil {
		m.GaugeFunc("gateway_ui_streams_open", "Open UI live streams (SSE).",
			func() float64 { return float64(c.hub.Streams()) })
	}
	switch last, ok, err := observability.LoadLastShutdown(c.dir); {
	case err != nil:
		log.Warn("last shutdown record unreadable; its metrics are off", zap.String("path", c.dir))
	case ok:
		m.LastShutdown(last)
	}
}

// storeFailures are the store's failure counts; zero with capture off or a store that
// does not count (a test fake).
func (c *captureRun) storeFailures() store.Failures {
	if c == nil {
		return store.Failures{}
	}
	if f, ok := c.store.(interface{ Failures() store.Failures }); ok {
		return f.Failures()
	}
	return store.Failures{}
}

// loss is everything capture has lost since start (spec 045 D7). Capture-off deliveries
// are not a loss, and parse failures are not either: the raw exchange is stored. With
// capture off there is no store or sink, so every count is zero (D12).
func (c *captureRun) loss() observability.Loss {
	if c == nil {
		return observability.Loss{}
	}
	var hc hooks.Counts
	if c.hooks != nil {
		hc = c.hooks.Counts()
	}
	sf := c.storeFailures()
	return observability.Loss{
		HookEventsDropped:  hc.QueueFull + hc.Memory + hc.Oversize + hc.Unreadable,
		CapturesDropped:    c.sink.Counts().DroppedQueueFull + c.budget.Dropped() + c.effects.proxyCounts().Dropped,
		StoreWriteFailures: sf.Writes,
		BlobWriteFailures:  sf.BlobWrites,
	}
}

// health is the provider /healthz and /api/health read; since is the process start.
func (c *captureRun) health(since time.Time) func() observability.Health {
	return func() observability.Health {
		h := observability.HealthOf(c.loss(), since)
		if c != nil { // capture off: no run, nothing marked
			h.UnwatchedFolders = c.unwatched.unwatchedFolders()
			h.Keep = c.keepHealth()
			h.Convert = c.convertHealth()
		}
		return h
	}
}

// openTunnels is how many proxy tunnels are open now; 0 with the proxy off.
func (c *captureRun) openTunnels() int64 {
	if !c.proxyOn() {
		return 0
	}
	return int64(c.effects.proxy.Open())
}

// recordShutdown leaves this stop's record in the capture directory, for the next
// start's metrics (spec 021 AC7). A failure costs only those metrics.
func (c *captureRun) recordShutdown(start time.Time, callsCut, tunnelsCut int64, log *zap.Logger) {
	if c == nil {
		return
	}
	now := time.Now()
	rec := observability.LastShutdown{At: now, Duration: now.Sub(start).Seconds(), CallsCut: callsCut, TunnelsCut: tunnelsCut}
	if err := observability.SaveLastShutdown(c.dir, rec); err != nil {
		log.Warn("cannot save the shutdown record", zap.String("path", c.dir))
	}
}

// proxyOn reports whether the gateway's own proxy listeners are serving.
func (c *captureRun) proxyOn() bool { return c != nil && c.effects != nil && c.effects.proxy != nil }

// proxyCounts are the network recorder's counters, zero with the sensor off.
func (e *effectsRun) proxyCounts() netproxy.Counts {
	if e == nil || e.rec == nil {
		return netproxy.Counts{}
	}
	return e.rec.Counts()
}

// counts are the sensors' counters for the shutdown line.
func (e *effectsRun) counts() effects.Counts {
	if e == nil {
		return effects.Counts{}
	}
	return e.runner.Counts()
}

// effectRules finds a client's effect rules through its profile.
func effectRules(profiles []core.Profile) effects.Rules {
	return func(client string) core.EffectRules {
		for _, p := range profiles {
			if p.Name() == client {
				if r, ok := p.(core.EffectRules); ok {
					return r
				}
			}
		}
		return nil
	}
}

// storeOpenReason is a fixed reason for a failed store open; a store of a newer gateway has
// its two schema numbers in it.
func storeOpenReason(err error) string {
	var newer *store.NewSchemaError
	var noRoom *store.NoRoomError
	var differ *store.UpgradeDifferError
	switch {
	case errors.As(err, &noRoom):
		return noRoom.Reason()
	case errors.As(err, &differ):
		return differ.Reason()
	case errors.Is(err, context.Canceled):
		return "stopped while the store was being upgraded: nothing was lost, and the next start does it again"
	case errors.As(err, &newer):
		return newer.Reason()
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, syscall.EROFS):
		return "read-only file system"
	case errors.Is(err, syscall.ENOSPC):
		return "no space left on device"
	case errors.Is(err, syscall.ENOTDIR):
		return "not a directory"
	default:
		return "cannot open or migrate"
	}
}

// options turns capture on in the registry; with capture off there are none.
func (c *captureRun) options() []core.RegistryOption {
	if c == nil {
		return nil
	}
	return []core.RegistryOption{core.WithCapture(core.Capture{
		Sink:         c.sink,
		Budget:       c.budget,
		MaxBodyBytes: c.maxBodyBytes,
		Principal:    core.LocalPrincipal{},
	})}
}

// close stops the sink, then closes the store, and returns how many exchanges were
// left undrained when ctx ran out.
func (c *captureRun) close(ctx context.Context) (undrained int, err error) {
	if c == nil {
		return 0, nil
	}
	if c.pruneStop != nil {
		c.pruneStop() // a cleanup holds the one writer: it stops between batches, before the drain needs it
	}
	if c.indexStop != nil {
		c.indexStop() // the same for the indexing
	}
	if c.convertStop != nil {
		c.convertStop() // and for the conversion of old bodies
	}
	if c.hub != nil {
		c.hub.Close()
	}
	// Cancel the UI's work at once, but wait for it only after capture has drained: the UI
	// never takes the drain's budget (observability ranks above it).
	if c.stopBG != nil {
		c.stopBG()
	}
	if c.hooks != nil {
		c.hooks.Close(ctx)
	}
	if c.files != nil {
		c.files.Close() // what it did not get to is read after the next start
	}
	// After the hook sink: its last events may still signal a checkpoint.
	c.effects.close(ctx)
	undrained = c.sink.Close(ctx)
	c.waitUIWork()
	c.waitPrune() // before the store closes under a cleanup in hand
	for _, done := range []<-chan error{c.indexDone, c.convertDone} {
		if done != nil {
			select { // cancelled above; each stops between transactions
			case <-done:
			case <-time.After(uiWorkTimeout):
			}
		}
	}
	err = c.store.Close()
	if c.reader != nil {
		_ = c.reader.Close()
	}
	return undrained, err
}

// waitUIWork waits for the UI's background work, already cancelled, before the reader and
// the store close under it (spec 047 F1): a build or view job mid-read would otherwise
// reopen the database after it is closed. The disk cache's write in hand ends whole; no
// later write starts. It has its own budget, uiWorkTimeout, and spends none of the
// drain's.
func (c *captureRun) waitUIWork() {
	if c.stopBG == nil {
		return
	}
	budget := uiWorkTimeout
	if c.uiBudget > 0 {
		budget = c.uiBudget
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	if c.uiHold != nil {
		c.uiHold(ctx)
	}
	c.hub.Wait(ctx)
	c.views.Wait(ctx)
	c.digests.Wait(ctx)
	c.timelines.Wait(ctx)
	c.disk.Wait(ctx)
}

// stop is close plus the one capture stopped line (spec 002, Shutdown): what was left
// undrained, every drop and failure count, and the budget's peak (research Q12).
func (c *captureRun) stop(ctx context.Context, log *zap.Logger) {
	if c == nil {
		return
	}
	undrained, err := c.close(ctx)
	if err != nil {
		// Every write had finished, so nothing is lost; the error names the path.
		log.Warn("store close failed", zap.Error(err))
	}
	counts := c.sink.Counts()
	var hc hooks.Counts
	if c.hooks != nil {
		hc = c.hooks.Counts()
	}
	ec, pc := c.effects.counts(), c.effects.proxyCounts()
	log.Info("capture stopped",
		zap.Int64("effects_checkpoints", ec.Checkpoints),
		zap.Int64("effects_stored", ec.EffectsStored+pc.Stored),
		zap.Int64("effects_git_failures", ec.GitFailures),
		zap.Int64("effects_proxy_dropped", pc.Dropped),
		zap.Int64("effects_proxy_store_failed", pc.Failed),
		zap.Int64("hooks_queue_full", hc.QueueFull),
		zap.Int64("hooks_memory", hc.Memory),
		zap.Int64("hooks_oversize", hc.Oversize),
		zap.Int64("hooks_unreadable", hc.Unreadable),
		zap.Int64("hooks_capture_off", hc.CaptureOff),
		zap.Int64("hooks_not_json", hc.NotJSON),
		zap.Int64("hooks_store_failed", hc.StoreFailed),
		zap.Int("undrained", undrained),
		zap.Int64("dropped_queue_full", counts.DroppedQueueFull),
		zap.Int64("dropped_memory", c.budget.Dropped()),
		zap.Int64("store_failed", counts.StoreFailed),
		zap.Int64("parse_failed", counts.ParseFailed),
		zap.Int64("memory_peak_bytes", c.budget.Peak()),
	)
}

// The UI's client rules must satisfy the timeline's optional PromptTitler: the view finds it
// by type assertion, so a drift in PromptTitle's signature would turn the title rule off
// without a failing test (046 P3-d).
var _ timeline.PromptTitler = claudecode.Profile{}

// The page finds the client's name and start command the same way (GET /api/clients).
var _ ui.ClientNamer = claudecode.Profile{}
var _ ui.ToolLabeler = claudecode.Profile{}

// uiRules maps each client with UI rules to them.
func uiRules() map[string]ui.ClientRules {
	return map[string]ui.ClientRules{claudecode.Name: claudecode.Profile{}}
}

// orgLabeler is an adapter whose responses name the organisation a call was billed to, and
// that makes a short label of it (spec 064).
type orgLabeler interface {
	OrgLabel(response http.Header) string
}

// orgLabel is the organisation label of one call's response headers, "" for a protocol
// that has none.
func orgLabel(protocol string, response http.Header) string {
	adapters, _ := registered()
	for _, a := range adapters {
		if l, ok := a.(orgLabeler); ok && a.Name() == protocol {
			return l.OrgLabel(response)
		}
	}
	return ""
}

// viewSettings is what every session view is built with for cfg: the page's and an export's.
func viewSettings(cfg config.Config) ui.ViewSettings {
	home, _ := os.UserHomeDir()
	return ui.ViewSettings{
		Rules: uiRules(), Skew: cfg.Effects.Attribution.Skew, Secrets: cfg.SecretAlerts.Rules(home),
		Accounts: cfg.Accounts, OrgLabel: orgLabel,
	}
}

// runnerRef is the checkpoint runner, once it exists. The UI hub is built before the
// runner (the runner publishes to the hub), so it reads the runner's folders marked too
// big to watch through this.
type runnerRef struct {
	runner atomic.Pointer[effects.Runner]
}

// unwatched lists the session's folders marked too big to watch; none before the runner
// exists, with effects off, or on a nil ref.
func (r *runnerRef) unwatched(id store.SessionIdent) []string {
	if r == nil {
		return nil
	}
	if rn := r.runner.Load(); rn != nil {
		return rn.Unwatched(id)
	}
	return nil
}

// unwatchedFolders is how many folders are marked, across sessions.
func (r *runnerRef) unwatchedFolders() int {
	if r == nil {
		return 0
	}
	if rn := r.runner.Load(); rn != nil {
		return rn.UnwatchedFolders()
	}
	return 0
}
