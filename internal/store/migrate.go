package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations are applied in order; migration i brings user_version to i+1. A step
// is never edited once released: a change is a new step.
var migrations = []string{
	// 1: content, exchanges, events (plan, SQLite store).
	`
CREATE TABLE content (
  hash     TEXT PRIMARY KEY,
  size     INTEGER NOT NULL,
  location TEXT NOT NULL CHECK (location IN ('inline', 'blob')),
  data     BLOB,
  CHECK ((location = 'inline') = (data IS NOT NULL))
) WITHOUT ROWID;

CREATE TABLE exchanges (
  request_id          TEXT PRIMARY KEY,
  principal_id        TEXT NOT NULL,
  protocol            TEXT NOT NULL,
  client              TEXT NOT NULL,
  auth                TEXT NOT NULL,
  method              TEXT NOT NULL,
  path                TEXT NOT NULL,
  query               TEXT NOT NULL,
  request_headers     TEXT NOT NULL,
  response_headers    TEXT NOT NULL,
  status              INTEGER NOT NULL,
  started_at          INTEGER NOT NULL,
  ttfb_ns             INTEGER,
  ended_at            INTEGER NOT NULL,
  stream              INTEGER NOT NULL,
  request_truncated   INTEGER NOT NULL,
  response_truncated  INTEGER NOT NULL,
  request_incomplete  INTEGER NOT NULL,
  truncated           INTEGER GENERATED ALWAYS AS (request_truncated OR response_truncated) VIRTUAL,
  client_disconnected INTEGER NOT NULL,
  upstream_aborted    INTEGER NOT NULL,
  gateway_error       TEXT,
  request_body        TEXT REFERENCES content(hash),
  response_body       TEXT REFERENCES content(hash),
  parse               TEXT CHECK (parse IN ('ok','partial','skipped','unsupported_encoding','failed'))
);
CREATE INDEX exchanges_started_at ON exchanges(started_at);
CREATE INDEX exchanges_principal ON exchanges(principal_id, started_at);

CREATE TABLE events (
  request_id     TEXT NOT NULL REFERENCES exchanges(request_id),
  seq            INTEGER NOT NULL,
  kind           TEXT NOT NULL,
  schema_version INTEGER NOT NULL,
  principal_id   TEXT NOT NULL,
  source         TEXT,
  partial        INTEGER NOT NULL,
  content_hash   TEXT REFERENCES content(hash),
  tool_call_id   TEXT,
  payload        TEXT NOT NULL,
  PRIMARY KEY (request_id, seq)
) WITHOUT ROWID;
CREATE INDEX events_content ON events(content_hash);
CREATE INDEX events_tool_call ON events(tool_call_id);
CREATE INDEX events_principal ON events(principal_id, kind);
`,
	// 2: the opaque session key a client profile reports (feature 003).
	`
ALTER TABLE exchanges ADD COLUMN session_key TEXT;
CREATE INDEX exchanges_session ON exchanges(principal_id, client, session_key, started_at);
`,
	// 3: harness hook events (feature 010). No header column: nothing credential-
	// bearing can land. Identical payloads are separate rows; dedup is read-side.
	`
CREATE TABLE hook_events (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  seq          INTEGER NOT NULL,
  principal_id TEXT NOT NULL,
  client       TEXT NOT NULL,
  session_key  TEXT,
  tool_use_id  TEXT,
  phase        TEXT NOT NULL,
  source_name  TEXT NOT NULL,
  tool_name    TEXT NOT NULL,
  agent_id     TEXT NOT NULL,
  agent_type   TEXT NOT NULL,
  input_hash   TEXT REFERENCES content(hash),
  payload_hash TEXT NOT NULL REFERENCES content(hash),
  received_at  INTEGER NOT NULL
);
CREATE INDEX hook_events_session ON hook_events(principal_id, client, session_key, received_at, seq);
CREATE INDEX hook_events_tool_use ON hook_events(tool_use_id);
`,
	// 4: file and network effects, and each session's last checkpoint (feature 014,
	// ADR 0014). No header column: nothing credential-bearing can land. A NULL
	// session_key is an unassigned effect.
	`
CREATE TABLE effects (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  principal_id TEXT NOT NULL,
  client       TEXT NOT NULL,
  session_key  TEXT,
  kind         TEXT NOT NULL CHECK (kind IN ('file_change','file_read','net_conn')),
  at           INTEGER NOT NULL,
  root TEXT, path TEXT, change TEXT, size INTEGER, mode TEXT,
  after_hash  TEXT REFERENCES content(hash),
  before_hash TEXT REFERENCES content(hash),
  hook_id     INTEGER,
  detail      TEXT,
  host TEXT, port INTEGER, via TEXT,
  bytes_up INTEGER, bytes_down INTEGER, ended_at INTEGER, outcome TEXT
);
CREATE INDEX effects_session ON effects(principal_id, client, session_key, id);

CREATE TABLE effect_snapshots (
  principal_id TEXT NOT NULL,
  client       TEXT NOT NULL,
  session_key  TEXT NOT NULL,
  root         TEXT NOT NULL,
  path         TEXT NOT NULL,
  size         INTEGER, mtime_ns INTEGER, hash TEXT,
  copy_hash    TEXT REFERENCES content(hash),
  PRIMARY KEY (principal_id, client, session_key, root, path)
) WITHOUT ROWID;
`,
	// 5: effect attribution evidence (feature 015, ADR 0015): a file change's checkpoint
	// window, and the folder each hook event says its harness works in.
	`
ALTER TABLE effects ADD COLUMN window_from INTEGER;
ALTER TABLE effects ADD COLUMN window_to INTEGER;
ALTER TABLE hook_events ADD COLUMN work_dir TEXT;
`,
	// 6: drop events_tool_call and events_principal (spec 041 S3): no query reads them, and
	// they take most of the events indexes' size. events_content stays until garbage
	// collection exists.
	`
DROP INDEX IF EXISTS events_tool_call;
DROP INDEX IF EXISTS events_principal;
`,
	// 7: cleanup by age (spec 061). An index on every column that refers to content(hash)
	// and had none, so the "is this hash still used" check and the foreign-key check on a
	// content delete are lookups, not table scans; partial, since most of these columns
	// are often NULL.
	// prune_state holds the generation every cleanup transaction that changes what readers
	// see raises (caches key on it), and legacy_below: calls up to that exchange rowid were
	// parsed before this step and are indexed later, in short transactions (D27).
	// prune_pending holds the hashes whose last known reference a cleanup removed, and
	// whether their blob file has been moved to its trash name, so a crash at any point is
	// repaired and finished by the next run. prune_marks holds the sessions a cleanup has
	// marked: every reader hides their rows older than the mark's cutoff, and later
	// transactions delete them (D24).
	// A call's content references beyond its columns (D25): content_links records, once per
	// parent, which hashes a stored message or tool reference names, and event_content the
	// few hashes of a call nothing else reaches (system prompt, tools), plus an empty-hash
	// row that marks the call as indexed.
	`
CREATE INDEX exchanges_request_body ON exchanges(request_body) WHERE request_body IS NOT NULL;
CREATE INDEX exchanges_response_body ON exchanges(response_body) WHERE response_body IS NOT NULL;
CREATE INDEX hook_events_input ON hook_events(input_hash) WHERE input_hash IS NOT NULL;
CREATE INDEX hook_events_payload ON hook_events(payload_hash);
CREATE INDEX effects_after ON effects(after_hash) WHERE after_hash IS NOT NULL;
CREATE INDEX effects_before ON effects(before_hash) WHERE before_hash IS NOT NULL;
CREATE INDEX effect_snapshots_copy ON effect_snapshots(copy_hash) WHERE copy_hash IS NOT NULL;

CREATE TABLE prune_state (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  generation   INTEGER NOT NULL,
  legacy_below INTEGER NOT NULL
);
INSERT INTO prune_state (id, generation, legacy_below)
  VALUES (1, 0, (SELECT COALESCE(MAX(rowid), 0) FROM exchanges));

CREATE TABLE prune_pending (
  hash    TEXT PRIMARY KEY,
  trashed INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
-- the rows a stopped cleanup can leave; repair at start reads only these (D34)
CREATE INDEX prune_pending_trashed ON prune_pending(hash) WHERE trashed = 1;

CREATE TABLE prune_marks (
  principal_id TEXT NOT NULL,
  client       TEXT NOT NULL,
  session_key  TEXT NOT NULL,
  cutoff       INTEGER NOT NULL,
  PRIMARY KEY (principal_id, client, session_key)
) WITHOUT ROWID;

CREATE TABLE event_content (
  hash       TEXT NOT NULL,
  request_id TEXT NOT NULL,
  PRIMARY KEY (hash, request_id)
) WITHOUT ROWID;
CREATE INDEX event_content_request ON event_content(request_id);

CREATE TABLE content_links (
  parent TEXT NOT NULL,
  child  TEXT NOT NULL,
  PRIMARY KEY (parent, child)
) WITHOUT ROWID;
CREATE INDEX content_links_child ON content_links(child);
`,

	// 8: how long a tool ran, as the client's hook says it (spec 070): run time without the
	// wait for an approval. Null on every row stored before this step and on a hook that
	// says nothing; readers then use the gap between the hooks. The index serves a file's
	// history across sessions.
	`
ALTER TABLE hook_events ADD COLUMN duration_ms INTEGER;
CREATE INDEX effects_file_changes ON effects(root, path, at) WHERE kind = 'file_change';
`,

	// 9: calls read from the client's own session file (spec 076, ADR 0031). origin says where
	// a call comes from; every call stored before this step came through the proxy, which is the
	// column's default, so no row is rewritten. response_id is the provider's id of the reply,
	// by which one call is never stored twice; it is null on older rows. caller_agent and
	// caller_parent say who sent a call that has no request headers ('' is the main agent), and
	// request_missing why such a call has no request body.
	// session_sources holds a session that did not run in a terminal: calls of its file from
	// before since are never taken, which a cleanup raises, so what it removed stays away. The
	// row outlives the cleanup and holds no content. rev grows with every change a reader shows.
	// pruned_before is the latest cutoff a cleanup removed a session with, for a session that had
	// no row here at that time.
	// session_files holds how far each file of such a session was read, by agent ('' for the
	// main agent) and not by path, a hash of the bytes before that place, and whether it was
	// understood: read_state is the worst of them.
	`
ALTER TABLE exchanges ADD COLUMN origin TEXT NOT NULL DEFAULT 'proxy';
ALTER TABLE exchanges ADD COLUMN response_id TEXT;
ALTER TABLE exchanges ADD COLUMN caller_agent TEXT;
ALTER TABLE exchanges ADD COLUMN caller_parent TEXT;
ALTER TABLE exchanges ADD COLUMN request_missing TEXT;
CREATE INDEX exchanges_response_id ON exchanges(principal_id, client, response_id) WHERE response_id IS NOT NULL;

ALTER TABLE prune_state ADD COLUMN pruned_before INTEGER NOT NULL DEFAULT 0;

CREATE TABLE session_sources (
  principal_id   TEXT NOT NULL,
  client         TEXT NOT NULL,
  session_key    TEXT NOT NULL,
  source         TEXT NOT NULL,
  first_at       INTEGER NOT NULL,
  since          INTEGER NOT NULL,
  client_version TEXT NOT NULL DEFAULT '',
  read_state     TEXT NOT NULL DEFAULT '',
  seen_at        INTEGER NOT NULL DEFAULT 0,
  rev            INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (principal_id, client, session_key)
) WITHOUT ROWID;

CREATE TABLE session_files (
  principal_id TEXT NOT NULL,
  client       TEXT NOT NULL,
  session_key  TEXT NOT NULL,
  agent_id     TEXT NOT NULL,
  read_to      INTEGER NOT NULL,
  mark         TEXT NOT NULL,
  state        TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (principal_id, client, session_key, agent_id)
) WITHOUT ROWID;
`,

	// 10: request bodies as deltas (spec 078). base is the full copy a delta leans on; NULL, as on
	// every older row, is a full copy, so no row is rewritten. whole_bodies holds the request
	// bodies that stay whole: a request body in a file with no base and no row here was stored
	// before this step and not looked at yet.
	`
ALTER TABLE content ADD COLUMN base TEXT REFERENCES content(hash);
CREATE INDEX content_base ON content(base) WHERE base IS NOT NULL;
CREATE TABLE whole_bodies (
  hash TEXT PRIMARY KEY REFERENCES content(hash) ON DELETE CASCADE
) WITHOUT ROWID;
`,

	// 11: repeated messages stored once (spec 079, lists.go). event_shares says that a call takes
	// the rows 1 to up_to of its list from another call, which has a full list. prune_state.rewrite
	// is 1 while the file is still to be made smaller after the upgrade. shareOldLists runs after
	// this text and turns the rows stored before into this form; events_shared comes last.
	`
CREATE TABLE event_shares (
  request_id TEXT PRIMARY KEY REFERENCES exchanges(request_id),
  source     TEXT NOT NULL REFERENCES exchanges(request_id),
  up_to      INTEGER NOT NULL CHECK (up_to >= 1),
  CHECK (source <> request_id)
) WITHOUT ROWID;
CREATE INDEX event_shares_source ON event_shares(source);
ALTER TABLE prune_state ADD COLUMN rewrite INTEGER NOT NULL DEFAULT 0;
`,
}

// listsVersion is the schema version that stores repeated messages once.
const listsVersion = 11

// migrate brings the database to len(migrations) inside one BEGIN IMMEDIATE, so
// two processes opening the same store can't both apply a step. A database newer
// than this binary is refused. u does the part of step 11 that is not SQL; it may be nil for a
// store with nothing in it.
func migrate(ctx context.Context, db *sql.DB, u *upgrade) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("migrate: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	var version int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("migrate: read user_version: %w", err)
	}
	if version > len(migrations) {
		return &NewSchemaError{Has: version, Knows: len(migrations)}
	}
	for i := version; i < len(migrations); i++ {
		if _, err := conn.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("migrate: step %d: %w", i+1, err)
		}
		if i+1 == listsVersion {
			if u != nil {
				if err := u.shareOldLists(ctx, conn); err != nil {
					return fmt.Errorf("migrate: step %d: %w", i+1, err)
				}
			}
			if _, err := conn.ExecContext(ctx, keepSharedSQL); err != nil {
				return fmt.Errorf("migrate: step %d: %w", i+1, err)
			}
		}
	}
	if version < len(migrations) {
		// PRAGMA takes no bound parameters; the value is an int this package owns.
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations))); err != nil {
			return fmt.Errorf("migrate: set user_version: %w", err)
		}
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("migrate: commit: %w", err)
	}
	return nil
}
