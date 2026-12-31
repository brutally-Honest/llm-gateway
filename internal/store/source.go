package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// SessionSource is a session that did not run in a terminal: where it ran, and what is known
// of the session file its client writes (ADR 0031).
type SessionSource struct {
	Source string // core.SourceApp
	// FirstAt is when its first hook event arrived. Since is the time before which no call of
	// its file is taken: before recording was turned on, or removed by a cleanup.
	FirstAt, Since int64
	ClientVersion  string // the client's own version, as its file says it; "" until it was read
	ReadState      string // one of the Read states
	SeenAt         int64  // when its last hook event arrived
}

// The read states of a session's file.
const (
	ReadPending = ""        // not read yet
	ReadOK      = "ok"      // read, and its lines were understood
	ReadUnknown = "unknown" // read, and its lines were not understood
	ReadRefused = "refused" // not in a folder the gateway may read, or too large
)

// noteSource records in tx that a hook event came from a session that is not in a terminal.
// A new session starts at the first such event this store ever got, and never before what a
// cleanup removed: a terminal session a cleanup removed can go on in the app, and its file
// still has the old calls.
func noteSource(ctx context.Context, tx *sql.Tx, h *HookRecord) error {
	if h.Source == "" || h.Event.SessionKey == "" {
		return nil
	}
	at := h.ReceivedAt.UnixNano()
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_sources
		(principal_id, client, session_key, source, first_at, since, seen_at, rev)
		VALUES (?1, ?2, ?3, ?4, ?5, MAX(
			MIN(?5, COALESCE((SELECT MIN(first_at) FROM session_sources WHERE principal_id = ?1 AND client = ?2), ?5)),
			(SELECT pruned_before FROM prune_state WHERE id = 1)), ?5, 1)
		ON CONFLICT (principal_id, client, session_key) DO UPDATE SET seen_at = MAX(seen_at, excluded.seen_at)`,
		h.PrincipalID, h.Client, h.Event.SessionKey, h.Source, at); err != nil {
		return fmt.Errorf("note session source: %w", err)
	}
	return nil
}

// FilePlace is how far a session file was read, and a hash of the bytes before that place,
// by which a file that was replaced is told from one that grew.
type FilePlace struct {
	ReadTo int64
	Mark   string
}

// FileCall is one finished call read from a session file, parsed.
type FileCall struct {
	Exchange *core.Exchange
	Status   core.ParseStatus
	Events   []core.StoredEvent
	Contents []core.Content
}

// FileRead is what one read of a session file found.
type FileRead struct {
	Session SessionIdent
	Agent   string // the subagent whose file it is; "" for the session's own
	Place   FilePlace
	Calls   []FileCall
	// ClientVersion and State are kept as they were when "".
	ClientVersion string
	State         string
}

// ErrNoSource is a file read for a session no hook event has announced.
var ErrNoSource = errors.New("session has no source")

// SaveFileRead stores what a read found and how far it got in one transaction, so a crash
// between the two can neither lose a call nor store it twice. A call is left out when a call
// with the provider's id of its reply is stored already, from the proxy or from a file, or when
// it ended before the session's since: a cleanup raises that under the same write lock. It
// returns the request ids of the calls it stored.
func (s *Store) SaveFileRead(ctx context.Context, r FileRead) (saved []string, err error) {
	var items []content
	rows := make([]exchangeInsert, len(r.Calls))
	parsed := make([][]content, len(r.Calls))
	for i, c := range r.Calls {
		if rows[i], err = exchangeRow(c.Exchange, &items); err != nil {
			return nil, s.counted(fmt.Errorf("store %s: %w", s.path, err))
		}
		parsed[i] = parsedContent(c.Contents)
		items = append(items, parsed[i]...)
	}
	id := []any{r.Session.Principal, r.Session.Client, r.Session.Key}
	err = s.counted(s.write(ctx, items, func(tx *sql.Tx) error {
		saved = saved[:0]
		var since int64
		err := tx.QueryRowContext(ctx, `SELECT since FROM session_sources
			WHERE principal_id = ? AND client = ? AND session_key = ?`, id...).Scan(&since)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoSource
		}
		if err != nil {
			return fmt.Errorf("read session source: %w", err)
		}
		for i, c := range r.Calls {
			ex := c.Exchange
			if max(ex.Start.UnixNano(), ex.End.UnixNano()) < since {
				continue
			}
			// By the call's own id too: a failed call has no id of the provider.
			var there bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM exchanges WHERE request_id = ?1)
				OR EXISTS (SELECT 1 FROM exchanges WHERE principal_id = ?2 AND client = ?3 AND response_id = ?4)`,
				ex.RequestID, ex.PrincipalID, ex.Client, nullString(responseID(c.Events))).Scan(&there); err != nil {
				return fmt.Errorf("look for the call: %w", err)
			}
			if there {
				continue
			}
			if err := rows[i].insert(ctx, tx); err != nil {
				return err
			}
			if err := insertParse(ctx, tx, ex.RequestID, ex.PrincipalID, c.Status, c.Events, parsed[i]); err != nil {
				return err
			}
			saved = append(saved, ex.RequestID)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO session_files
			(principal_id, client, session_key, agent_id, read_to, mark) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (principal_id, client, session_key, agent_id)
			DO UPDATE SET read_to = excluded.read_to, mark = excluded.mark`,
			append(id, r.Agent, r.Place.ReadTo, r.Place.Mark)...); err != nil {
			return fmt.Errorf("keep the place in the session file: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE session_sources SET rev = rev + 1,
			client_version = CASE WHEN ?4 = '' THEN client_version ELSE ?4 END,
			read_state = CASE WHEN ?5 = '' THEN read_state ELSE ?5 END
			WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
				AND ((?4 <> '' AND client_version <> ?4) OR (?5 <> '' AND read_state <> ?5))`,
			append(id, r.ClientVersion, r.State)...); err != nil {
			return fmt.Errorf("update session source: %w", err)
		}
		return nil
	}))
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// FilePlaceOf reads how far a session's file was read: the zero place when it never was.
func (s *Store) FilePlaceOf(ctx context.Context, id SessionIdent, agent string) (FilePlace, error) {
	var p FilePlace
	err := s.db.QueryRowContext(ctx, `SELECT read_to, mark FROM session_files
		WHERE principal_id = ? AND client = ? AND session_key = ? AND agent_id = ?`,
		id.Principal, id.Client, id.Key, agent).Scan(&p.ReadTo, &p.Mark)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return FilePlace{}, fmt.Errorf("store %s: place in the session file: %w", s.path, err)
	}
	return p, nil
}

const sourceColumns = `source, first_at, since, client_version, read_state, seen_at`

// SessionSources reads every session with a source that a reader can still see, by identity.
// The row of a session a cleanup removed stays in the store and is left out here.
func (c *CtxReader) SessionSources() (map[SessionIdent]SessionSource, error) {
	rows, err := c.q().QueryContext(c.ctx, `SELECT principal_id, client, session_key, `+sourceColumns+`
		FROM session_sources ss WHERE EXISTS (SELECT 1 FROM hook_events h WHERE h.principal_id = ss.principal_id
			AND h.client = ss.client AND h.session_key = ss.session_key AND `+liveHookH+`)
		OR EXISTS (SELECT 1 FROM exchanges e WHERE e.principal_id = ss.principal_id
			AND e.client = ss.client AND e.session_key = ss.session_key AND `+liveExchangeE+`)`)
	if err != nil {
		return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[SessionIdent]SessionSource{}
	for rows.Next() {
		var id SessionIdent
		var v SessionSource
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key,
			&v.Source, &v.FirstAt, &v.Since, &v.ClientVersion, &v.ReadState, &v.SeenAt); err != nil {
			return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
		}
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
	}
	return out, nil
}

// SessionSource reads one session's source; ok is false for a session in a terminal.
func (c *CtxReader) SessionSource(id SessionIdent) (v SessionSource, ok bool, err error) {
	err = c.q().QueryRowContext(c.ctx, `SELECT `+sourceColumns+` FROM session_sources
		WHERE principal_id = ? AND client = ? AND session_key = ?`, id.Principal, id.Client, id.Key).
		Scan(&v.Source, &v.FirstAt, &v.Since, &v.ClientVersion, &v.ReadState, &v.SeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionSource{}, false, nil
	}
	if err != nil {
		return SessionSource{}, false, fmt.Errorf("store %s: session source: %w", c.r.path, err)
	}
	return v, true, nil
}

// LastClientVersion is the client version of the session with a source that was used last,
// of those whose file was read; "" when there is none.
func (c *CtxReader) LastClientVersion(client string) (string, error) {
	var v string
	err := c.q().QueryRowContext(c.ctx, `SELECT client_version FROM session_sources
		WHERE client = ? AND client_version <> '' ORDER BY seen_at DESC LIMIT 1`, client).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store %s: last client version: %w", c.r.path, err)
	}
	return v, nil
}

// SourceHook is the last hook event of a session that is not in a terminal.
type SourceHook struct {
	Session SessionIdent
	Phase   string
	Payload []byte
}

// maxSourceHooks is how many sessions LastSourceHooks gives.
const maxSourceHooks = 50

// LastSourceHooks are the last hook events of the sessions with a source that were used since a
// time, the latest first: what says which files to read on after a start. One whose payload
// cannot be read is left out.
func (s *Store) LastSourceHooks(ctx context.Context, since time.Time) ([]SourceHook, error) {
	fail := func(err error) ([]SourceHook, error) {
		return nil, fmt.Errorf("store %s: last hooks: %w", s.path, err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ss.principal_id, ss.client, ss.session_key, h.phase, h.payload_hash
		FROM session_sources ss JOIN hook_events h ON h.id = (SELECT x.id FROM hook_events x
			WHERE x.principal_id = ss.principal_id AND x.client = ss.client AND x.session_key = ss.session_key
			ORDER BY x.received_at DESC, x.seq DESC LIMIT 1)
		WHERE ss.seen_at >= ? ORDER BY ss.seen_at DESC LIMIT ?`, since.UnixNano(), maxSourceHooks)
	if err != nil {
		return fail(err)
	}
	var out []SourceHook
	var hashes []string
	for rows.Next() {
		var h SourceHook
		var hash string
		if err := rows.Scan(&h.Session.Principal, &h.Session.Client, &h.Session.Key, &h.Phase, &hash); err != nil {
			_ = rows.Close()
			return fail(err)
		}
		out, hashes = append(out, h), append(hashes, hash)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return fail(err)
	}
	// The same read the page uses, on the store's own connection.
	dec, err := zstd.NewReader(nil)
	if err != nil {
		return fail(err)
	}
	defer dec.Close()
	r := &Reader{db: s.db, dir: s.dir, path: s.path, dec: dec}
	kept := out[:0]
	for i, h := range out {
		if h.Payload, err = r.contentCtx(ctx, hashes[i]); err == nil {
			kept = append(kept, h)
		}
	}
	return kept, nil
}
