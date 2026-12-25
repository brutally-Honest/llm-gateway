package ui

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// at is the time sec seconds into the test's day.
func at(sec int) time.Time { return baseTime.Add(time.Duration(sec) * time.Second) }

// 070 AC17: the command's list is the page's rows for the range, newest first, the start
// itself included, with the count of the whole range beside a cut list.
func TestSessions_RangeOrderAndCap(t *testing.T) {
	e := splitEnv(t)
	const n = MaxSessions + 20
	for i := range n {
		// pairs of sessions share one time, so the order needs its tie-break
		e.agentCall(fmt.Sprintf("c%04d", i), fmt.Sprintf("k%04d", i), "", "m1", i/2, 1)
	}
	list := func(q SessionsQuery) SessionsList {
		t.Helper()
		l, err := e.d.Sessions(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	all := list(SessionsQuery{Since: at(0), Limit: n})
	if all.Total != n || len(all.Items) != MaxSessions {
		t.Fatalf("total %d, rows %d; want %d and %d", all.Total, len(all.Items), n, MaxSessions)
	}
	seen := map[string]bool{}
	for i, s := range all.Items {
		if s.Pending || s.ModelCalls != 1 || seen[s.ID] {
			t.Fatalf("row %d = %+v, want one built row per session", i, s)
		}
		seen[s.ID] = true
		if i > 0 && s.LastAt > all.Items[i-1].LastAt {
			t.Fatalf("row %d is newer than the one before it", i)
		}
	}
	// a session's last activity is its call's end, one second after the start
	part := list(SessionsQuery{Since: at(n/2 - 4), Limit: 3})
	if part.Total != 8 || len(part.Items) != 3 || part.Items[0].ID != all.Items[0].ID {
		t.Errorf("range = total %d, %d rows; want 8 sessions, 3 rows", part.Total, len(part.Items))
	}
	if none := list(SessionsQuery{Since: at(n), Limit: 3}); none.Total != 0 || none.Items == nil || len(none.Items) != 0 {
		t.Errorf("after the last session = %+v, want an empty list", none)
	}
	var page sessionsPage
	if err := json.Unmarshal(e.get("/api/sessions?limit=3").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for i, s := range page.Items {
		if s.ID != all.Items[i].ID {
			t.Errorf("row %d is %s, the page has %s", i, all.Items[i].ID, s.ID)
		}
	}
}

// 070 AC17: a session whose data cannot be read keeps its row, marked, and the others are
// complete.
func TestSessions_UnreadableSessionKeepsItsRow(t *testing.T) {
	e := splitEnv(t)
	e.agentCall("c1", "good", "", "m1", 1, 1)
	e.agentCall("c2", "bad", "", "m1", 2, 1)
	execOnStore(t, e.dir, `UPDATE exchanges SET request_headers = '{' WHERE request_id = 'c2'`)
	l, err := e.d.Sessions(t.Context(), SessionsQuery{Since: at(0), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Items) != 2 || !l.Items[0].Pending || l.Items[0].SessionKey != "bad" || l.Items[0].ExchangeCount != 1 {
		t.Fatalf("rows = %+v, want the unreadable session first, marked", l.Items)
	}
	if l.Items[1].Pending || l.Items[1].ModelCalls != 1 {
		t.Errorf("the other row = %+v, want it complete", l.Items[1])
	}
}

// 070 AC17: every answer prints the start of its range in UTC, with its fraction.
func TestSinceText(t *testing.T) {
	in := time.Date(2026, 12, 20, 15, 30, 0, 500_000_000, time.FixedZone("east", 5*3600+1800))
	if got := sinceText(in); got != "2026-12-20T10:00:00.5Z" {
		t.Errorf("sinceText = %s", got)
	}
}

// 070 AC17: a time that does not fit the store's nanoseconds is refused, not wrapped round.
func TestParseSince_RefusesTimesTheStoreCannotCompare(t *testing.T) {
	for _, v := range []string{"1678-01-01T00:00:00Z", "2261-12-31T23:59:59Z", "2026-12-20T10:00:00.5+05:30"} {
		got, err := ParseSince(v)
		if err != nil || !time.Unix(0, got.UnixNano()).Equal(got) {
			t.Errorf("ParseSince(%s) = %v, %v; want the same time back from its nanoseconds", v, got, err)
		}
	}
	for _, v := range []string{"", "x", "2026-12-20", "0001-01-01T00:00:00Z", "1677-12-31T23:59:59Z", "2262-01-01T00:00:00Z", "9999-01-01T00:00:00Z"} {
		if got, err := ParseSince(v); err == nil {
			t.Errorf("ParseSince(%q) = %v, want an error", v, got)
		}
	}
	e := splitEnv(t)
	for _, path := range []string{"/api/files", "/api/tools", "/api/costs", "/api/today"} {
		if rec := e.get(path + "?since=9999-01-01T00:00:00Z"); rec.Code != 400 {
			t.Errorf("%s from the year 9999 = %d, want 400", path, rec.Code)
		}
	}
}
