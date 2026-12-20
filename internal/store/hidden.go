package store

// Marked sessions (spec 061 D24). A cleanup deletes a session in two steps: one short
// transaction marks it in prune_marks, after checking under the write lock that its last
// activity is still before the cutoff; later transactions delete its rows a batch at a
// time. Every reader hides the rows a mark covers from the moment it commits, so to every
// reader a session is either all there or all gone, however many transactions its
// deletion takes and wherever a crash stops it. The next cleanup finishes what is marked.
//
// A mark covers the session's rows whose own time is before the mark's cutoff: the time a
// cleanup judges activity by (exchanges: start or end, whichever is later; hook events:
// receipt; effects: start or end). Every row the session had when it was marked is older
// than the cutoff, and a row stored after it is newer (a call's row is written when it
// ends, a hook event when it arrives), so a session used again after it was marked shows
// only its new rows, and only the old ones are deleted.
//
// Each condition below begins with an uncorrelated check that prune_marks is empty, which
// SQLite evaluates once per statement: with no cleanup in progress, the cost is that one
// lookup.

// markedRow is the condition that row q (a table name or alias) of a session table is
// covered by a mark, given at, the SQL for the row's own time.
func markedRow(q, at string) string {
	return `EXISTS (SELECT 1 FROM prune_marks pm WHERE pm.principal_id = ` + q + `.principal_id
		AND pm.client = ` + q + `.client AND pm.session_key = ` + q + `.session_key AND ` + at + ` < pm.cutoff)`
}

func live(q, at string) string {
	return `(NOT EXISTS (SELECT 1 FROM prune_marks) OR NOT ` + markedRow(q, at) + `)`
}

// The row times a cleanup judges activity by.
func exchangeAt(q string) string { return `MAX(` + q + `.started_at, ` + q + `.ended_at)` }
func hookAt(q string) string     { return q + `.received_at` }
func effectAt(q string) string {
	return `MAX(` + q + `.at, COALESCE(` + q + `.ended_at, ` + q + `.at))`
}

// liveExchange, liveHook and liveEffect are true for a row no mark covers.
func liveExchange(q string) string { return live(q, exchangeAt(q)) }
func liveHook(q string) string     { return live(q, hookAt(q)) }
func liveEffect(q string) string   { return live(q, effectAt(q)) }
