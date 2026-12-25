package store

// Reads for the file history (spec 070, lane 1): changed files over a range, and one file's
// changes across sessions, both from effects of kind file_change through the index
// effects_file_changes. Every query keeps to rows no cleanup has marked (liveEffect).

import "fmt"

// FileChangeRow is one stored file change of a session, with only what the file history reads.
type FileChangeRow struct {
	ID         int64
	Principal  string
	Client     string
	SessionKey string
	At         int64 // unix nanoseconds
	Root       string
	Path       string
	Change     string
	Size       int64
	AfterHash  string
	BeforeHash string
	WindowFrom int64 // when the checkpoint that saw it started looking; 0 when unknown
	WindowTo   int64 // when that checkpoint finished; 0 when unknown
}

// The order is the index's, so the changes of one file in one folder come together, oldest first.
var fileChangeSelect = `SELECT id, principal_id, client, session_key, at, COALESCE(root, ''), path,
	COALESCE(change, ''), COALESCE(size, 0), COALESCE(after_hash, ''), COALESCE(before_hash, ''),
	COALESCE(window_from, 0), COALESCE(window_to, 0)
FROM effects WHERE kind = 'file_change' AND session_key IS NOT NULL AND path IS NOT NULL AND ` + liveEffect("effects")

const fileChangeOrder = ` ORDER BY root, path, at, id`

// fileChangedSince keeps every change, however old, of the files changed at or after a time, so
// a list of a range folds the records of one change exactly as one file's history does.
const fileChangedSince = ` AND path IN (SELECT path FROM effects WHERE kind = 'file_change' AND session_key IS NOT NULL AND at >= ?)`

// FileChanges lists every session's changes, of any age, of the files that changed at or after
// since (unix nanoseconds).
func (c *CtxReader) FileChanges(since int64) ([]FileChangeRow, error) {
	return c.fileChanges(fileChangeSelect+fileChangedSince+fileChangeOrder, since)
}

// SessionFileEffects lists one session's changes of the file at path, as whole effect rows, in
// id order.
func (c *CtxReader) SessionFileEffects(session SessionIdent, path string) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ?
		AND e.kind = 'file_change' AND e.path = ? AND `+liveEffectE+` ORDER BY e.id`,
		session.Principal, session.Client, session.Key, path)
}

// FileChangesOfPath lists every session's changes of the file at this absolute path.
func (c *CtxReader) FileChangesOfPath(path string) ([]FileChangeRow, error) {
	return c.fileChanges(fileChangeSelect+` AND path = ?`+fileChangeOrder, path)
}

func (c *CtxReader) fileChanges(q string, args ...any) ([]FileChangeRow, error) {
	rows, err := c.r.db.QueryContext(c.ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: file changes: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileChangeRow
	for rows.Next() {
		var f FileChangeRow
		if err := rows.Scan(&f.ID, &f.Principal, &f.Client, &f.SessionKey, &f.At, &f.Root, &f.Path,
			&f.Change, &f.Size, &f.AfterHash, &f.BeforeHash, &f.WindowFrom, &f.WindowTo); err != nil {
			return nil, fmt.Errorf("store %s: file changes: %w", c.r.path, err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: file changes: %w", c.r.path, err)
	}
	return out, nil
}
