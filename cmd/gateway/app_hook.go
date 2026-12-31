package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/logging"
)

// `gateway app-hook` is what the hooks of a Claude app session run (spec 076). Its output
// can reach the model or the user, so it says nothing, ever, and always exits 0.

const (
	// appHookLimit is the time for everything: reading the event, the identity check and
	// the delivery. appHookStop ends the process if something still holds it, which leaves
	// room for the process to start within a second in all.
	appHookLimit = 900 * time.Millisecond
	appHookStop  = 950 * time.Millisecond
	// appHookMaxBody is the largest event passed on.
	appHookMaxBody = 32 << 20
)

const appHookUsage = claudecode.AppHookCommand + " [-url <api url>] [-token-file <abs path>]"

// appHookExit ends the process when the time is up. Tests replace it.
var appHookExit = os.Exit

func runAppHook(d deps) (code int) {
	defer func() { _ = recover(); code = exitOK }() // a panic would print
	stop := time.AfterFunc(appHookStop, func() { appHookExit(exitOK) })
	defer stop.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), appHookLimit)
	defer cancel()

	flags := flag.NewFlagSet(claudecode.AppHookCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	url := flags.String("url", "http://"+config.Defaults().ListenAddr, "the API listener's base URL")
	tokenFile := flags.String("token-file", "", "the identity token file (absolute path)")
	switch err := flags.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		printUsage(d.stdout, appHookUsage)
		return exitOK
	case err != nil || flags.NArg() > 0:
		return exitOK
	}
	getenv := func(k string) string {
		v, _ := d.lookupEnv(k)
		return v
	}
	if !claudecode.AppHookWanted(getenv, *url) {
		// Read and dropped, not kept: a client may report a hook that leaves its input
		// unread as failed, and these hooks run for terminal sessions too.
		drain(ctx, d.stdin)
		return exitOK
	}
	if *tokenFile == "" {
		*tokenFile, _ = identity.Path(d.lookupEnv)
	}
	if !filepath.IsAbs(*tokenFile) {
		return exitOK
	}
	body, ok := readEvent(ctx, d.stdin)
	if !ok {
		return exitOK
	}
	deliver(ctx, *url, *tokenFile, body)
	return exitOK
}

// within runs read and waits for it until ctx ends: an input that never ends must not hold
// the hook. false means it did not finish.
func within(ctx context.Context, read func()) bool {
	done := logging.Go(zap.NewNop(), "app-hook-stdin", func() error {
		read()
		return nil
	})
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

func drain(ctx context.Context, r io.Reader) {
	if r != nil {
		within(ctx, func() { _, _ = io.Copy(io.Discard, io.LimitReader(r, appHookMaxBody)) })
	}
}

// readEvent reads the whole event; ok is false when there is none, it is too large or it did
// not end in time.
func readEvent(ctx context.Context, r io.Reader) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	var body []byte
	var err error
	if !within(ctx, func() { body, err = io.ReadAll(io.LimitReader(r, appHookMaxBody+1)) }) {
		return nil, false
	}
	return body, err == nil && len(body) > 0 && len(body) <= appHookMaxBody
}

// deliver hands body to the hooks endpoint, after the gateway proved it is the gateway
// (ADR 0024). Every failure is silent.
func deliver(ctx context.Context, apiURL, tokenFile string, body []byte) {
	deadline, _ := ctx.Deadline()
	left := time.Until(deadline)
	if left <= 0 || identity.Check(apiURL, tokenFile, left) != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(apiURL, "/")+claudecode.HooksPath(), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(hooks.SourceHeader, core.SourceApp)
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		// never follow a redirect to somewhere else
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}
