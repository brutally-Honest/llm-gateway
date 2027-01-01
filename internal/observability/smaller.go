package observability

import (
	"strconv"
	"strings"
)

// Convert is where making the stored request bodies smaller is (spec 078), as the gateway has it
// in memory.
type Convert struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Waiting string `json:"waiting,omitempty"` // recording, cleanup or disk
	// Store tells the folder that is converted from another, as Keep.Store does.
	Store string `json:"store"`
}

// The states of Smaller. A state is never renamed or reused.
const (
	SmallerRunning    = "running"     // a gateway works on it now
	SmallerWaiting    = "waiting"     // a gateway has work and waits; Waiting says for what
	SmallerNotRunning = "not_running" // calls are left, and nothing works on them now
	SmallerDone       = "done"        // nothing is left to do
	SmallerUnknown    = "unknown"     // the store cannot say: it is not upgraded yet
)

// Smaller is the progress of making older calls smaller, as the page, `gateway storage` and
// `gateway doctor` give it.
type Smaller struct {
	State string `json:"state"`
	// Done and Total count the request bodies kept in files; both are absent when unknown.
	Done    *int   `json:"done,omitempty"`
	Total   *int   `json:"total,omitempty"`
	Waiting string `json:"waiting,omitempty"`
}

// SmallerFrom is the progress: what a running gateway says of its work on this store (live, nil
// for none) and else what the store's rows say (done and total).
func SmallerFrom(live *Convert, done, total int) Smaller {
	s := Smaller{State: SmallerDone, Done: &done, Total: &total}
	switch {
	case live != nil && live.Running:
		d, t := live.Done, live.Total
		s.State, s.Done, s.Total, s.Waiting = SmallerRunning, &d, &t, live.Waiting
		if s.Waiting != "" {
			s.State = SmallerWaiting
		}
	case done < total:
		s.State = SmallerNotRunning
	}
	return s
}

// Words is the progress in one line for a person.
func (s Smaller) Words() string {
	if s.State == SmallerUnknown || s.Done == nil || s.Total == nil {
		return "progress of making older calls smaller is unknown: the store is not upgraded yet (start the gateway once)"
	}
	count := thousands(*s.Done) + " of " + thousands(*s.Total)
	switch s.State {
	case SmallerRunning:
		return "making older calls smaller, " + count
	case SmallerWaiting:
		why := map[string]string{"recording": "a call is being recorded", "cleanup": "a cleanup runs", "disk": "the disk is almost full"}[s.Waiting]
		if why == "" {
			why = s.Waiting
		}
		return "making older calls smaller, " + count + "; waiting: " + why
	case SmallerNotRunning:
		return "not making older calls smaller now, " + count + " done"
	}
	return "nothing left to make smaller"
}

// thousands is n with a comma between groups of three digits, as the page writes it.
func thousands(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 && s[i-1] != '-' {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
