// Package sessionfile reads the calls of a session from the file its client writes of it, for
// a session whose calls do not come through the proxy (ADR 0031). It owns the paths, the
// limits, how far a file was read and when it is read again. What a line means is a client's
// Format; this package names no client.
package sessionfile

import (
	"io"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// Format is what a client's profile knows of its session files.
type Format interface {
	// Owns reports whether path is, by its name, the file of the session with that key, or
	// of its subagent when agent is set.
	Owns(path, session, agent string) bool
	// Patterns are the globs, below a root, of the files of the session with that key and of
	// its subagents: a session can move to another folder, and a hook can name the wrong one.
	Patterns(session string) (main, agents string)
	// AgentID is the subagent whose file path is; "" when it is not one.
	AgentID(path string) string
	// NewParser reads one file from its start; agent is "" for the session's own.
	NewParser(agent string) Parser
}

// Parser takes a file's lines in order and gives the calls they hold.
type Parser interface {
	// Line takes one whole line, without its line end, that begins at off. The parser keeps
	// none of its bytes. Calls of a line that is old were taken before: only its pieces count.
	Line(off int64, line []byte, old bool)
	// Skipped is told of a line that was too long to read.
	Skipped(off int64)
	// EndTurn says that a turn ended with this reply. When a reply since the last end has that
	// text, it and every call before it are whole, and the answer is true. A call after it stays
	// open: the next turn may have begun already.
	EndTurn(reply string) bool
	// Settle says that the file has stopped growing. A call whose lines say that it is the last
	// of its turn, and that all of it is there, is then whole. ended is when an event
	// last said that a turn was over, zero for never: a call whose lines are not newer is whole
	// too when it stopped to use a tool and its tools are there.
	Settle(ended time.Time)
	// Working says that the lines end in the middle of a turn: more will come.
	Working() bool
	// Flush says that no more lines come for a call still open whose lines are not newer than
	// until: all of it that will ever be there is.
	Flush(until time.Time)
	// Next is the oldest finished call that was not taken yet. r reads the file.
	Next(r io.ReaderAt) (c Call, ok bool)
	// Waiting is where the first line of the oldest call begins that was not taken yet, or that
	// could not be understood, so a later start, or a later version, reads it again; ok is false
	// when there is none.
	Waiting() (off int64, ok bool)
	// Seen is what the lines said so far.
	Seen() Seen
}

// Seen is what a file's lines said of the session.
type Seen struct {
	Version string // the client's version; "" when no line has it
	Calls   int    // the replies seen
	Lines   int
	Unknown bool // a line that should hold a call could not be understood
}

// Call is one finished model call as the file tells it.
type Call struct {
	// Key is the call's own id in the file: the same call read twice has the same one.
	Key        string
	Protocol   string
	Start, End time.Time
	// Began is no later than the call's start: Start itself when the file has the request's
	// time, else the time of the line the call answers.
	Began  time.Time
	Agent  core.CallAgent
	Status int // the HTTP status, when the file says one; else 0
	// Request is the rebuilt request body, nil when it is missing, and Missing then says why.
	Request  []byte
	Missing  string
	Response []byte
	// Parse is what the protocol's parser is given. It can say what the stored call does not
	// know, such as a method.
	Parse core.ParseInput
}
