package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// Shared message lists (spec 079, ADR 0034). Each call sends its whole conversation again, so
// most of its event rows are equal to those of an earlier call. A call has a full list: every
// row is its own. Or it shares: event_shares names one call with a full list and the last seq
// it takes from it, and the call stores only the rows before (the request, seq 0) and after.
//
//   - Only rows 1 to up_to are shared, all of them request history, each equal in every
//     column except request_id. So a call's request, answer and usage are always its own
//     rows, and a call with events always has a row of its own.
//   - A call is never shared from while it shares itself: insertShare checks it under the
//     write lock, so reading a list takes one step and never a chain.
//   - Rows of a stored call never change. A cleanup deletes a call only when no other shares
//     from it (prune.go).
//
// Every read of a whole list runs listSQL: one statement, so one state of the store.

// eventColumns are a row's columns beside request_id.
const eventColumns = `seq, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload`

// listSQL reads the whole list of call ?1 in seq order.
const listSQL = `SELECT ?1 AS request_id, ` + eventColumns + ` FROM events
	WHERE request_id = (SELECT source FROM event_shares WHERE request_id = ?1)
	AND seq BETWEEN 1 AND (SELECT up_to FROM event_shares WHERE request_id = ?1)
	UNION ALL SELECT request_id, ` + eventColumns + ` FROM events WHERE request_id = ?1
	ORDER BY seq`

const (
	// listCandidates is how many full lists a new list is compared with.
	listCandidates = 8
	// listLookBack is how many of the session's calls before the new one say which full lists
	// are in use. The main conversation and its subagents are calls of one session.
	listLookBack = 64
	// listCacheBytes bounds the digests kept of recent full lists: 32 bytes for each row.
	listCacheBytes = 16 << 20
	digestSize     = sha256.Size
)

// listRow is an event row without its request_id: what two rows must have equal to be shared.
type listRow struct {
	seq, version       int64
	kind, principal    string
	source, hash, call sql.NullString
	partial            bool
	payload            string
}

func (r *listRow) history() bool {
	return r.source.Valid && r.source.String == string(core.SourceRequestHistory)
}

func newListRow(e core.StoredEvent, principal string) listRow {
	return listRow{seq: int64(e.Seq), version: core.SchemaVersion, kind: string(e.Kind), principal: principal,
		source: nullString(string(e.Source)), hash: nullString(e.ContentHash), call: nullString(e.ToolCallID),
		partial: e.Partial, payload: string(e.Payload)}
}

// digester makes the digest of rows, reusing one buffer.
type digester struct{ buf []byte }

// add appends r's digest to out. Every value has its length before it, and NULL is not "".
func (d *digester) add(out []byte, r *listRow) []byte {
	b := d.buf[:0]
	str := func(s string) {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	null := func(s sql.NullString) {
		if !s.Valid {
			b = append(b, 0)
			return
		}
		b = append(b, 1)
		str(s.String)
	}
	b = binary.AppendVarint(b, r.seq)
	b = binary.AppendVarint(b, r.version)
	if r.partial {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	str(r.kind)
	str(r.principal)
	null(r.source)
	null(r.hash)
	null(r.call)
	str(r.payload)
	d.buf = b
	sum := sha256.Sum256(b)
	return append(out, sum[:]...)
}

// shareable is the digests of the rows of a list another call could share, or this one could
// take from another: the run of request history from seq 1. A list of another shape has none,
// so it is stored whole.
func shareable(rows []listRow) []byte {
	if len(rows) < 2 || rows[0].seq != 0 || rows[0].history() {
		return nil
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].seq <= rows[i-1].seq {
			return nil
		}
	}
	var d digester
	var out []byte
	for i := 1; i < len(rows) && rows[i].seq == int64(i) && rows[i].history(); i++ {
		out = d.add(out, &rows[i])
	}
	return out
}

// share is the part of a list a call takes from another; the zero value is a full list.
type share struct {
	source string
	upTo   int
}

// takes reports whether the row with this seq is the other call's.
func (s share) takes(seq int) bool { return seq >= 1 && seq <= s.upTo }

// recentListsSQL is the full lists that the calls of ?1's session before it have or share, the
// latest call first. A call with no session gives none. CROSS JOIN keeps the order of the joins.
const recentListsSQL = `SELECT COALESCE(s.source, e.request_id) FROM exchanges me
	CROSS JOIN exchanges e ON e.principal_id = me.principal_id AND e.client = me.client
		AND e.session_key = me.session_key AND e.started_at <= me.started_at
	LEFT JOIN event_shares s ON s.request_id = e.request_id
	WHERE me.request_id = ?1 AND me.session_key IS NOT NULL AND e.request_id <> ?1
	ORDER BY e.started_at DESC, e.rowid DESC LIMIT ?2`

// usableList is the condition that call ?2 has a full list with rows 1 to ?3 and that no
// cleanup has marked it. A cleanup deletes a marked call's rows from the first one on.
var usableList = `NOT EXISTS (SELECT 1 FROM event_shares WHERE request_id = ?2)
	AND EXISTS (SELECT 1 FROM events WHERE request_id = ?2 AND seq = 1)
	AND EXISTS (SELECT 1 FROM events WHERE request_id = ?2 AND seq = ?3)
	AND EXISTS (SELECT 1 FROM exchanges u WHERE u.request_id = ?2 AND ` + liveExchange("u") + `)`

// insertShareSQL stores that ?1 shares rows 1 to ?3 of ?2, unless that is not allowed: ?2 must
// be usable and in ?1's session, and nothing may share from ?1.
var insertShareSQL = `INSERT INTO event_shares (request_id, source, up_to) SELECT ?1, ?2, ?3 WHERE ` + usableList + `
	AND NOT EXISTS (SELECT 1 FROM event_shares WHERE source = ?1)
	AND EXISTS (SELECT 1 FROM exchanges a JOIN exchanges b ON b.request_id = ?2 AND b.principal_id = a.principal_id
		AND b.client = a.client AND b.session_key = a.session_key WHERE a.request_id = ?1)`

// wornSQL is the length of the full list ?1, and how many rows of their own the calls that
// share it have. A list's seqs have no gaps, so a call's last one says how many it has:
// those after the shared run, and its request.
const wornSQL = `SELECT (SELECT COALESCE(MAX(seq), 0) + 1 FROM events WHERE request_id = ?1),
	(SELECT COALESCE(SUM(MAX((SELECT COALESCE(MAX(seq), 0) FROM events WHERE request_id = s.request_id) - s.up_to, 0) + 1), 0)
		FROM event_shares s WHERE s.source = ?1)`

// shareList decides how call id stores its list of total rows, whose shareable digests are
// mine, and inserts the share. It runs inside the write transaction that stores the call, so
// what it checks is true when that commits. The zero share means: store every row.
//
// Of the full lists in use, the one with the longest equal run is taken; the search ends at
// one that has nine tenths of the rows. A full list is stored when sharing saves less than
// half of the rows, or when the calls that share the chosen one have as many rows of their own
// as it has.
func (s *Store) shareList(ctx context.Context, tx execer, id string, total int, mine []byte) (share, error) {
	fail := func(err error) (share, error) { return share{}, fmt.Errorf("share the list of %s: %w", id, err) }
	if len(mine)/digestSize*2 < total {
		return share{}, nil // not half of it could be shared
	}
	var recent []string
	if err := scanRows(ctx, tx, recentListsSQL, []any{id, listLookBack}, &recent); err != nil {
		return fail(err)
	}
	var best share
	tried := map[string]bool{}
	for _, source := range recent {
		if tried[source] || len(tried) == listCandidates {
			continue
		}
		theirs, err := s.listDigests(ctx, tx, source)
		if err != nil {
			return fail(err)
		}
		if len(theirs) == 0 {
			continue // not parsed yet, or nothing to share
		}
		tried[source] = true
		if run := commonStart(mine, theirs) / digestSize; run > best.upTo {
			best = share{source, run}
		}
		if best.upTo*digestSize*10 >= len(mine)*9 {
			break
		}
	}
	if best.upTo*2 < total {
		return share{}, nil
	}
	var length, own int
	if err := tx.QueryRowContext(ctx, wornSQL, best.source).Scan(&length, &own); err != nil {
		return fail(err)
	}
	if own >= length {
		return share{}, nil
	}
	r, err := tx.ExecContext(ctx, insertShareSQL, id, best.source, best.upTo)
	if err != nil {
		return fail(err)
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return fail(err)
		}
		return share{}, nil // gone, or being cleaned up
	}
	return best, nil
}

// listDigests is the shareable digests of the full list of call id, from memory when it was
// stored or read lately. Rows of a stored call never change, so they stay right; whether the
// call is still there is asked when the share is inserted.
func (s *Store) listDigests(ctx context.Context, tx execer, id string) ([]byte, error) {
	if d := s.lists.get(id); d != nil {
		return d, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+eventColumns+` FROM events WHERE request_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var d digester
	var out []byte
	for want := int64(0); rows.Next(); want++ {
		var r listRow
		if err := scanListRow(rows, &r); err != nil {
			return nil, err
		}
		if want == 0 && r.seq == 0 && !r.history() {
			continue
		}
		if want == 0 || r.seq != want || !r.history() {
			break
		}
		out = d.add(out, &r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		s.lists.put(id, out)
	}
	return out, nil
}

func scanListRow(rows *sql.Rows, r *listRow) error {
	return rows.Scan(&r.seq, &r.kind, &r.version, &r.principal, &r.source, &r.partial, &r.hash, &r.call, &r.payload)
}

// unshare gives call id its full list: it copies the rows it shares and removes the share. So
// the call it shared from can go.
func unshare(ctx context.Context, tx execer, id string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (request_id, `+eventColumns+`)
		SELECT ?1, `+eventColumns+` FROM events WHERE request_id = (SELECT source FROM event_shares WHERE request_id = ?1)
		AND seq BETWEEN 1 AND (SELECT up_to FROM event_shares WHERE request_id = ?1)`, id); err != nil {
		return fmt.Errorf("copy the shared rows of %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event_shares WHERE request_id = ?`, id); err != nil {
		return fmt.Errorf("end the share of %s: %w", id, err)
	}
	return nil
}
