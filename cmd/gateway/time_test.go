package main

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// 074: `gateway time` says what GET /api/time says, and refuses bad flags without a prompt.
func TestTime_CommandMatchesAPI(t *testing.T) {
	dir := statsStore(t)
	since := time.Date(2026, 4, 11, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	code, doc, errs := runRead(t, runTime, dir, "time", "--since", since, "--json")
	if code != exitOK || !strings.HasPrefix(doc, `{"format":"llm-gateway.time","version":1,"since":"`) {
		t.Fatalf("time = %d %s %s", code, doc, errs)
	}
	sameAsAPI(t, dir, "llm-gateway.time", doc, "/api/time?since="+since)
	if code, text, _ := runRead(t, runTime, dir, "time", "--since", since); code != exitOK || !strings.Contains(text, "Where the time went since ") {
		t.Errorf("text = %d %s", code, text)
	}
	for _, args := range [][]string{{"time", "extra"}, {"time", "--account", ""}, {"time", "--account", strings.Repeat("x", 5000)}, {"time", "--since", "x"}} {
		if code, doc, _ := runRead(t, runTime, dir, append(args, "--json")...); code != exitConfig || !strings.Contains(doc, `"code":"usage"`) {
			t.Errorf("%.40q = %d %s", args, code, doc)
		}
	}
}

// 074: --account gives each read command the sessions the page's account list gives. The store's
// one session has no hook that names a folder, so its account is unknown.
func TestAccountFlag_MatchesAPI(t *testing.T) {
	dir := statsStore(t)
	since := time.Date(2026, 4, 11, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	for _, c := range []struct {
		name string
		cmd  readCmd
	}{{"tools", runTools}, {"costs", runCosts}, {"time", runTime}} {
		for _, account := range []string{"unknown", "nobody"} {
			code, doc, errs := runRead(t, c.cmd, dir, c.name, "--since", since, "--account", account, "--json")
			if code != exitOK {
				t.Fatalf("%s --account %s = %d %s %s", c.name, account, code, doc, errs)
			}
			sameAsAPI(t, dir, "llm-gateway."+c.name, doc, "/api/"+c.name+"?since="+since+"&account="+account)
			if has := strings.Contains(doc, `"Bash"`) || strings.Contains(doc, "made-up-model"); c.name != "time" && has != (account == "unknown") {
				t.Errorf("%s --account %s counts the session: %v", c.name, account, has)
			}
		}
		if code, text, _ := runRead(t, c.cmd, dir, c.name, "--since", since, "--account", "unknown"); code != exitOK || !strings.Contains(text, ", account unknown") {
			t.Errorf("%s says no account: %s", c.name, text)
		}
	}
	for account, want := range map[string]string{"unknown": `"total":1`, "nobody": `"items":[],"total":0`} {
		if code, doc, _ := runRead(t, runSessions, dir, "sessions", "--since", since, "--account", account, "--json"); code != exitOK || !strings.Contains(doc, want) {
			t.Errorf("sessions --account %s = %d %s", account, code, doc)
		}
	}
	if code, doc, _ := runRead(t, runTools, dir, "tools", "--session", "s", "--account", "unknown", "--json"); code != exitConfig || !strings.Contains(doc, "cannot be used together") {
		t.Errorf("--account with --session = %d %s", code, doc)
	}
}

// 074: in every recorded session a turn's model time, tool time without a model call and waiting
// add up to its clock, and the range's times are the sums of the turns the page shows.
func TestTime_EverySessionsTurnsAddUp(t *testing.T) {
	overlaps := 0
	for _, f := range goldenSessions() {
		t.Run(f.Name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := store.Open(dir, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			f.Fill(t, s)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			r, err := store.OpenReader(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			d := ui.ReadDeps(t.Context(), r, ui.ViewSettings{Rules: uiRules()})
			list, err := d.Sessions(t.Context(), ui.SessionsQuery{Since: time.Unix(0, 0), Limit: ui.MaxSessions})
			if err != nil || len(list.Items) == 0 {
				t.Fatalf("%d sessions, %v", len(list.Items), err)
			}
			var turns []timeline.Turn
			for _, one := range list.Items {
				view, err := d.View(t.Context(), one.ID)
				if err != nil {
					t.Fatal(err)
				}
				turns = append(turns, view.Turns...)
			}
			var want ui.TimePage
			for _, turn := range turns {
				if turn.ModelMS+turn.ToolOnlyMS+turn.WaitMS != turn.ClockMS || turn.ToolOnlyMS > turn.ToolMS || turn.ToolOnlyMS < 0 {
					t.Errorf("turn %d: model %d, tools alone %d of %d, waiting %d, clock %d", turn.N, turn.ModelMS, turn.ToolOnlyMS, turn.ToolMS, turn.WaitMS, turn.ClockMS)
				}
				if turn.ToolOnlyMS < turn.ToolMS {
					overlaps++
				}
				want.ClockMS, want.ModelMS, want.WaitingMS = want.ClockMS+turn.ClockMS, want.ModelMS+turn.ModelMS, want.WaitingMS+turn.WaitMS
			}
			got, err := d.Time(t.Context(), ui.TimeQuery{Since: time.Unix(0, 0)})
			if err != nil {
				t.Fatal(err)
			}
			if got.ClockMS != want.ClockMS || got.ModelMS != want.ModelMS || got.WaitingMS != want.WaitingMS {
				t.Errorf("range %+v, the page's turns %+v", got, want)
			}
		})
	}
	if overlaps == 0 {
		t.Error("no recorded session has a tool running beside a model call, so nothing proves the difference")
	}
}
