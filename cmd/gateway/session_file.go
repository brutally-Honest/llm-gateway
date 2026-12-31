package main

import (
	"context"
	"os"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/capture"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// catchUp is how long ago a session's last hook may be for its file to be read at the start:
// one that was not read to its end when the gateway stopped.
const catchUp = 24 * time.Hour

// startSessionFiles starts the reader of the session files that sessions of the Claude app
// write (ADR 0031). A session's hooks say which file to read; roots are the only folders one
// is read from, and rec says whether they are recorded now. stored is told of each call that was stored.
func startSessionFiles(st *store.Store, roots []string, rec *appRecording, stored func(capture.Committed), log *zap.Logger) *sessionfile.Reader {
	rd := sessionfile.New(sessionfile.Config{
		Store: st, Format: claudecode.SessionFormat{}, Roots: roots, Parsers: protocolParser, Log: log, Recording: rec.now,
		OnStored: func(calls []*core.Exchange) {
			for _, ex := range calls {
				if stored != nil {
					stored(capture.Committed{RequestID: ex.RequestID, PrincipalID: ex.PrincipalID, Client: ex.Client, SessionKey: ex.SessionKey})
				}
			}
		},
	})
	rec.start()
	if rec.now().Off {
		return rd
	}
	last, err := st.LastSourceHooks(rd.Context(), time.Now().Add(-catchUp))
	if err != nil {
		log.Warn("sessions to read on are not known", zap.Error(err))
	}
	for _, h := range last {
		rd.Notify(sessionfile.Event{Session: h.Session, Phase: core.HarnessPhase(h.Phase), At: h.At,
			Files: claudecode.Profile{}.HarnessFiles(h.Payload), MissedEnd: true})
	}
	return rd
}

// readSessionFile is the hook callback of rd: only a session that is not in a terminal has
// its file read.
func readSessionFile(rd *sessionfile.Reader) func(hooks.HookStored) {
	return func(h hooks.HookStored) {
		if h.Source == "" || h.Client != claudecode.Name {
			return
		}
		rd.Notify(sessionfile.Event{Session: store.SessionIdent{Principal: h.Principal, Client: h.Client, Key: h.SessionKey},
			Phase: h.Event.Phase, At: h.At, Files: h.Files})
	}
}

// protocolParser is the parser of a protocol by name; nil when it has none.
func protocolParser(protocol string) core.Parser {
	adapters, _ := registered()
	for _, a := range adapters {
		if p, ok := a.(core.ParsingAdapter); ok && a.Name() == protocol {
			return p.Parser()
		}
	}
	return nil
}

// sessionRoots are the folders the session files are read from: of ~/.claude, of
// the CLAUDE_CONFIG_DIR the gateway itself was started with, and of every folder the user
// named in ui.accounts. A hook's path is never a reason to add one.
func sessionRoots(accounts map[string]string, lookupEnv func(string) (string, bool)) []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	if home != "" {
		dirs = append(dirs, claudecode.DefaultConfigDir(home))
	}
	if lookupEnv != nil {
		if d, ok := lookupEnv(claudecode.ConfigDirEnv); ok {
			dirs = append(dirs, d)
		}
	}
	for folder := range accounts {
		dirs = append(dirs, config.AccountPath(folder, home))
	}
	return claudecode.SessionRoots(dirs)
}

// lastAppVersion is the Claude Code version of the app session used last in the store in dir,
// "" when there is none, or no store this gateway can read.
func lastAppVersion(dir string) string {
	r, err := store.OpenReader(dir)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()
	v, err := r.WithContext(context.Background()).LastClientVersion(claudecode.Name)
	if err != nil {
		return ""
	}
	return v
}
