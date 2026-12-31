package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// SessionIdent is the identity of a session: principal, client and key.
type SessionIdent struct {
	Principal, Client, Key string
}

// Version summarises what a session holds in aggregates that move on every write that
// can change its digest: an exchange insert (ExCount, ExMaxRow), a parse landing
// (Parsed) and a hook insert (HookCount, HookMaxID). A half the session lacks reads
// as zero. Gen is the store's prune generation (spec 061): every cleanup transaction
// raises it, so a version read before a cleanup never equals one read after, even when
// a deleted session's key comes back with the same counts and a reused exchange rowid.
// Comparable.
type Version struct {
	ExCount   int
	ExMaxRow  int64
	Parsed    int
	HookCount int
	HookMaxID int64
	Gen       int64
	// SourceRev is the revision of the session's row in session_sources, 0 without one: how
	// far its own file was read, and whether it was understood.
	SourceRev int64
}

// The version queries, shared with the query-plan test. Each is versionPrefix,
// one "(?,?,?)" per requested session, then its tail. They join on the full identity
// and group on it, never on the key alone.
const versionPrefix = `WITH l(p,c,k) AS (VALUES `

var (
	exchangeVersionTail = `) SELECT e.principal_id, e.client, e.session_key, COUNT(*), MAX(e.rowid), COUNT(e.parse)
FROM l JOIN exchanges e ON e.principal_id = l.p AND e.client = l.c AND e.session_key = l.k
WHERE ` + liveExchangeE + `
GROUP BY e.principal_id, e.client, e.session_key`

	hookVersionTail = `) SELECT h.principal_id, h.client, h.session_key, COUNT(*), MAX(h.id)
FROM l JOIN hook_events h ON h.principal_id = l.p AND h.client = l.c AND h.session_key = l.k
WHERE ` + liveHookH + `
GROUP BY h.principal_id, h.client, h.session_key`

	sourceVersionTail = `) SELECT s.principal_id, s.client, s.session_key, s.rev
FROM l JOIN session_sources s ON s.principal_id = l.p AND s.client = l.c AND s.session_key = l.k`
)

func versionSQL(tail string, n int) string {
	return versionPrefix + strings.TrimSuffix(strings.Repeat("(?,?,?),", n), ",") + tail
}

// SessionVersions reads the version of each requested session in one transaction
// and two grouped queries. Every requested session has an entry.
func (c *CtxReader) SessionVersions(ids []SessionIdent) (map[SessionIdent]Version, error) {
	out := make(map[SessionIdent]Version, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, 3*len(ids))
	for _, id := range ids {
		args = append(args, id.Principal, id.Client, id.Key)
		out[id] = Version{}
	}
	var tx queryer = c.tx // a snapshot reads on its own transaction
	if c.tx == nil {
		own, err := c.r.db.BeginTx(c.ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
		}
		defer func() { _ = own.Rollback() }()
		tx = own
	}

	var gen int64
	if err := tx.QueryRowContext(c.ctx, pruneGenerationSQL).Scan(&gen); err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	for _, id := range ids {
		out[id] = Version{Gen: gen}
	}

	rows, err := tx.QueryContext(c.ctx, versionSQL(exchangeVersionTail, len(ids)), args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	for rows.Next() {
		var id SessionIdent
		v := Version{Gen: gen}
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &v.ExCount, &v.ExMaxRow, &v.Parsed); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
		}
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	_ = rows.Close()

	rows, err = tx.QueryContext(c.ctx, versionSQL(hookVersionTail, len(ids)), args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id SessionIdent
		var n int
		var max int64
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &n, &max); err != nil {
			return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
		}
		v := out[id]
		v.HookCount, v.HookMaxID = n, max
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	_ = rows.Close()

	revs, err := tx.QueryContext(c.ctx, versionSQL(sourceVersionTail, len(ids)), args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	defer func() { _ = revs.Close() }()
	for revs.Next() {
		var id SessionIdent
		var rev int64
		if err := revs.Scan(&id.Principal, &id.Client, &id.Key, &rev); err != nil {
			return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
		}
		v := out[id]
		v.SourceRev = rev
		out[id] = v
	}
	if err := revs.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session versions: %w", c.r.path, err)
	}
	return out, nil
}

// folderSQL reads, for each requested session, the work_dir of its first hook event that
// names one: the order of HookEvents (received_at, seq, id) and the folder rule of the
// timeline view. The correlated subquery runs on hook_events_session.
var folderSQL = versionPrefix + `%s) SELECT l.p, l.c, l.k, (
	SELECT h.work_dir FROM hook_events h
	WHERE h.principal_id = l.p AND h.client = l.c AND h.session_key = l.k
		AND h.work_dir IS NOT NULL AND h.work_dir <> '' AND ` + liveHookH + `
	ORDER BY h.received_at, h.seq, h.id LIMIT 1)
FROM l`

// SessionFolders reads the working folder of each requested session in one query: the
// work_dir of its first hook event that names one. A session with none maps to "".
func (c *CtxReader) SessionFolders(ids []SessionIdent) (map[SessionIdent]string, error) {
	out := make(map[SessionIdent]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, 3*len(ids))
	for _, id := range ids {
		args = append(args, id.Principal, id.Client, id.Key)
		out[id] = ""
	}
	rows, err := c.r.db.QueryContext(c.ctx, fmt.Sprintf(folderSQL, strings.TrimSuffix(strings.Repeat("(?,?,?),", len(ids)), ",")), args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: session folders: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id SessionIdent
		var dir sql.NullString
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &dir); err != nil {
			return nil, fmt.Errorf("store %s: session folders: %w", c.r.path, err)
		}
		out[id] = dir.String
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session folders: %w", c.r.path, err)
	}
	return out, nil
}
