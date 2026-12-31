package sessionfile

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The limits of reading (spec 076, "Limits").
const (
	maxLine = 32 << 20
	maxRead = 64 << 20
	maxFile = 1 << 30
	// saveBytes is how much of rebuilt bodies one transaction stores at most, one call at
	// least, so that a long file read for the first time is never in memory whole.
	saveBytes = 16 << 20
	// markBytes is how much of the file before a place its mark covers.
	markBytes = 4096
)

// errOutside is a path that is not a session file this gateway may read.
var errOutside = errors.New("not a session file in an allowed folder")

// openFile opens path if it is a regular file below one of roots once every symlink is
// followed. The path comes from outside, so the file is opened through the root itself: a
// folder swapped for a symlink after the check cannot lead out of it.
func openFile(roots []string, path string, owns func(string) bool) (f *os.File, err error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, errOutside
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("resolve: %w", bare(err))
	}
	if !owns(real) {
		return nil, errOutside
	}
	for _, root := range roots {
		base, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue // a config folder that is not there
		}
		rel, err := filepath.Rel(base, real)
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			continue
		}
		dir, err := os.OpenRoot(base)
		if err != nil {
			continue
		}
		// Without O_NONBLOCK, opening a named pipe would wait for a writer.
		f, err := dir.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		_ = dir.Close()
		if err != nil {
			return nil, fmt.Errorf("open: %w", bare(err))
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			_ = f.Close()
			return nil, errOutside
		}
		return f, nil
	}
	return nil, errOutside
}

// bare is err without the path it names: paths are never logged.
func bare(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// fileKey names one file of one session.
type fileKey struct {
	session store.SessionIdent
	agent   string
}

// file is what is kept of a file between two reads.
type file struct {
	parser Parser
	pos    int64  // where the next line begins
	mark   string // of the bytes before pos
	saved  store.FilePlace
	oldTo  int64 // calls of lines before this were taken by an earlier run
	kept   bool  // a source state was stored for what was seen
	seen   Seen
	silent bool // a turn ended with a reply and the file never showed one
	again  bool // read from its start although an earlier run had read it
}

// markOf hashes the bytes before pos.
func markOf(r io.ReaderAt, pos int64) (string, error) {
	b := make([]byte, min(pos, markBytes))
	if _, err := r.ReadAt(b, pos-int64(len(b))); err != nil && len(b) > 0 {
		return "", fmt.Errorf("read: %w", bare(err))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// state readies a file's state: what is in memory when the file still begins the same, else a
// new parser that reads the file from its start and takes only what comes after the place the
// store has. A file that was replaced or cut has another mark there, and is read as new.
func (rd *Reader) state(ctx context.Context, key fileKey, r io.ReaderAt, size int64) (*file, error) {
	same := func(pos int64, mark string) (bool, error) {
		if pos > size {
			return false, nil
		}
		got, err := markOf(r, pos)
		return got == mark, err
	}
	if f := rd.files[key]; f != nil {
		ok, err := same(f.pos, f.mark)
		if err != nil || ok {
			return f, err
		}
		delete(rd.files, key)
	}
	again := false
	place, err := rd.cfg.Store.FilePlaceOf(ctx, key.session, key.agent)
	if err != nil {
		return nil, err
	}
	if place.Mark != "" {
		ok, err := same(place.ReadTo, place.Mark)
		if err != nil {
			return nil, err
		}
		if !ok {
			place, again = store.FilePlace{}, true
		}
	}
	mark, err := markOf(r, 0)
	if err != nil {
		return nil, err
	}
	f := &file{parser: rd.cfg.Format.NewParser(key.agent), mark: mark, saved: place, oldTo: place.ReadTo, again: again}
	if len(rd.files) >= maxFiles {
		rd.dropOldest()
	}
	rd.files[key] = f
	return f, nil
}

// readLines hands the file's new whole lines to the parser, up to maxRead bytes; more says
// there is more to read now. A last line without its end waits for the next read.
func (f *file) readLines(ctx context.Context, r io.ReaderAt, size int64) (more bool, err error) {
	from := f.pos
	br := bufio.NewReaderSize(io.NewSectionReader(r, from, size-from), 1<<20)
	var line []byte
	for f.pos-from < maxRead {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		line = line[:0]
		n, whole := int64(0), false
		for !whole {
			part, err := br.ReadSlice('\n')
			n += int64(len(part))
			if n <= maxLine {
				line = append(line, part...)
			}
			switch {
			case err == nil:
				whole = true
			case errors.Is(err, bufio.ErrBufferFull):
			case errors.Is(err, io.EOF):
				return false, nil
			default:
				return false, fmt.Errorf("read: %w", bare(err))
			}
		}
		if n > maxLine {
			f.parser.Skipped(f.pos)
		} else {
			f.parser.Line(f.pos, bytes.TrimRight(line, "\r\n"), f.pos < f.oldTo)
		}
		f.pos += n
	}
	return f.pos < size, nil
}

// RequestID is the id a call from a session file is stored with: the same call always has the
// same one, so it cannot be stored twice even when the reply has no id of the provider.
func RequestID(session store.SessionIdent, key string) string {
	sum := sha256.Sum256([]byte(session.Principal + "\x00" + session.Client + "\x00" + key))
	return base32.StdEncoding.EncodeToString(sum[:])[:26]
}

// parse turns a call of the file into what the store keeps, through the protocol's own parser.
func (rd *Reader) parse(session store.SessionIdent, c Call) store.FileCall {
	body := func(b []byte) core.Body {
		if b == nil {
			return core.Body{}
		}
		return core.Body{Chunks: [][]byte{b}, Size: int64(len(b))}
	}
	ex := &core.Exchange{
		RequestID: RequestID(session, c.Key), PrincipalID: session.Principal,
		Protocol: c.Protocol, Client: session.Client, Auth: core.AuthNone, SessionKey: session.Key,
		Status: c.Status, Start: c.Start, End: c.End,
		Origin: core.OriginSessionFile, Caller: c.Agent, RequestMissing: c.Missing,
		Request: body(c.Request), Response: body(c.Response),
	}
	out := store.FileCall{Exchange: ex, Status: core.ParseSkipped, Began: c.Began}
	p := rd.cfg.Parsers(c.Protocol)
	if p == nil {
		return out
	}
	in := c.Parse
	in.DecodeLimit = int64(len(in.RequestBody)+len(in.ResponseBody)) + 1
	res := p.Parse(in)
	events, contents, err := core.Canonicalize(res.Events, p.HashExcludedFields())
	if err != nil {
		out.Status = core.ParseFailed
		return out
	}
	out.Status, out.Events, out.Contents = res.Status, events, contents
	return out
}

// save stores the finished calls and the place, in as many transactions as their size asks.
func (rd *Reader) save(ctx context.Context, key fileKey, f *file, r io.ReaderAt, since time.Time) error {
	for {
		read := store.FileRead{Session: key.session, Agent: key.agent, Again: f.again, From: since}
		size := 0
		more := false
		for {
			c, ok := f.parser.Next(r)
			if !ok {
				break
			}
			read.Calls = append(read.Calls, rd.parse(key.session, c))
			if size += len(c.Request) + len(c.Response); size >= saveBytes {
				more = true
				break
			}
		}
		read.Place.ReadTo = max(f.pos, f.oldTo)
		if off, ok := f.parser.Waiting(); ok {
			read.Place.ReadTo = off
		}
		if f.pos < f.oldTo { // still on the lines an earlier run took
			read.Place = f.saved
		} else {
			var err error
			if read.Place.Mark, err = markOf(r, read.Place.ReadTo); err != nil {
				return err
			}
		}
		seen := f.parser.Seen()
		read.ClientVersion = seen.Version
		switch {
		case seen.Unknown, f.silent && seen.Calls == 0:
			seen.Unknown = true
			read.State = store.ReadUnknown
		case seen.Calls > 0:
			read.State = store.ReadOK
		}
		changed := !f.kept || seen.Version != f.seen.Version || seen.Unknown != f.seen.Unknown ||
			(seen.Calls > 0) != (f.seen.Calls > 0)
		if len(read.Calls) == 0 && read.Place == f.saved && !changed {
			return nil
		}
		saved, err := rd.cfg.Store.SaveFileRead(ctx, read)
		if err != nil {
			// The parser gave its calls away: the next read starts from the stored place.
			delete(rd.files, key)
			return err
		}
		f.saved, f.kept, f.seen = read.Place, true, seen
		if len(saved) > 0 && rd.cfg.OnStored != nil {
			calls := make([]*core.Exchange, 0, len(saved))
			for _, c := range read.Calls {
				if slices.Contains(saved, c.Exchange.RequestID) {
					calls = append(calls, c.Exchange)
				}
			}
			rd.cfg.OnStored(calls)
		}
		if !more {
			return nil
		}
	}
}
