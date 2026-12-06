package install

import "testing"

// Spec 052 AC21: doctor warns, from the /healthz body, when folders were marked too big to
// watch; with none marked (or an older gateway's body) it says nothing about them.
func TestDoctorWatchLimits(t *testing.T) {
	const marked = `{"status":"ok","since":"2026-11-26T09:00:00Z","lost":0,"counts":{"hook_events_dropped":0,"captures_dropped":0,"store_write_failures":0,"blob_write_failures":0},"unwatched_folders":2}`
	const none = `{"status":"ok","since":"2026-11-26T09:00:00Z","lost":0,"counts":{"hook_events_dropped":0,"captures_dropped":0,"store_write_failures":0,"blob_write_failures":0}}`

	f := installed(t)
	healthzFake(f, marked)
	rs := results(f)
	r, ok := rs["watch-limits"]
	if !ok || r.Level != Warn || r.Name != "Folders too big to watch" || r.Fix == "" {
		t.Fatalf("marked: %+v (found %v)", r, ok)
	}
	if rs["capture-health"].Level != Pass {
		t.Fatalf("a marked folder is not a capture loss: %+v", rs["capture-health"])
	}
	healthzFake(f, none)
	if r, ok := results(f)["watch-limits"]; ok {
		t.Errorf("no folder marked gave %+v", r)
	}
	healthzFake(f, `{"status":"ok"}`)
	if r, ok := results(f)["watch-limits"]; ok {
		t.Errorf("an older gateway's body gave %+v", r)
	}
}
