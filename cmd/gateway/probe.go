package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// probeLimit bounds the whole identity exchange, the same as the old `curl --max-time 1`.
const probeLimit = time.Second

// exitProbeFailed is any answer but a verified one; the shell function only tests for 0.
const exitProbeFailed = 1

const probeUsage = "probe -url <api url> -token-file <abs path>"

// startToken writes a fresh identity token to path and returns it, or nil with no path.
// A gateway that cannot write it still starts and answers "unknown": capture and
// proxying never depend on the token (spec 052 E14, ADR 0024).
func startToken(log *zap.Logger, path string) []byte {
	if path == "" {
		return nil
	}
	tok, err := identity.NewToken(path)
	if err != nil {
		// no path or error text: it may name the user's folders, and the reason is fixed
		log.Warn("identity token not written; the claude function will start plain Claude Code",
			zap.String("flag", "token-file"))
		return nil
	}
	return tok
}

// runProbe is `gateway probe`: exit 0 only when the program at -url proves it holds the
// token in -token-file (spec 052 AC12-AC16). It prints nothing on success. On a failed
// check it prints only the reason (an identity.Reason) on stderr; a usage error prints
// "gateway probe: <why>". Never a secret. The claude shell function runs it.
func runProbe(d deps) int {
	fail := func(why string) int {
		_, _ = fmt.Fprintln(d.errOut(), "gateway probe: "+why)
		return exitProbeFailed
	}
	flags := flag.NewFlagSet("probe", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	url := flags.String("url", "", "the API listener's base URL")
	tokenFile := flags.String("token-file", "", "the identity token file (absolute path)")
	switch err := flags.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		printUsage(d.stdout, probeUsage)
		return exitOK
	case err != nil:
		return fail("invalid flags")
	case flags.NArg() > 0 || *url == "" || !filepath.IsAbs(*tokenFile):
		return fail("usage: " + probeUsage)
	}
	if err := identity.Check(*url, *tokenFile, probeLimit); err != nil {
		// only the reason: the claude function shows it to the user as is (spec 053 #24)
		_, _ = fmt.Fprintln(d.errOut(), err.Error())
		return exitProbeFailed
	}
	return exitOK
}
