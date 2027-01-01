package observability

import "testing"

func TestSmallerFrom(t *testing.T) {
	run := &Convert{Running: true, Done: 1240, Total: 5300}
	for _, c := range []struct {
		name        string
		live        *Convert
		done, total int
		state, want string
	}{
		{"a gateway works on it", run, 1, 2, SmallerRunning, "making older calls smaller, 1,240 of 5,300"},
		{"it waits", &Convert{Running: true, Done: 1, Total: 2, Waiting: "disk"}, 0, 0, SmallerWaiting, "making older calls smaller, 1 of 2; waiting: the disk is almost full"},
		{"stopped with calls left", nil, 10, 1000000, SmallerNotRunning, "not making older calls smaller now, 10 of 1,000,000 done"},
		{"running gateway, not converting", &Convert{}, 1, 2, SmallerNotRunning, "not making older calls smaller now, 1 of 2 done"},
		{"nothing left", &Convert{Done: 2, Total: 2}, 2, 2, SmallerDone, "nothing left to make smaller"},
		{"no bodies at all", nil, 0, 0, SmallerDone, "nothing left to make smaller"},
	} {
		s := SmallerFrom(c.live, c.done, c.total)
		if s.State != c.state || s.Words() != c.want {
			t.Errorf("%s: %s %q, want %s %q", c.name, s.State, s.Words(), c.state, c.want)
		}
	}
	if got := (Smaller{State: SmallerUnknown}).Words(); got != "progress of making older calls smaller is unknown: the store is not upgraded yet (start the gateway once)" {
		t.Errorf("unknown: %q", got)
	}
}
