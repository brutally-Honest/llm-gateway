package main

import (
	"encoding/binary"
	"syscall"
	"time"
)

// sinceBoot is the wall clock minus the start of the computer. macOS moves kern.boottime along
// when the clock is set, so the difference counts sleep and does not follow the wall clock.
func sinceBoot() (time.Duration, bool) {
	// A timeval: 8 bytes of seconds, 4 of microseconds, padding, whose last zero Sysctl drops.
	s, err := syscall.Sysctl("kern.boottime")
	if err != nil || len(s) < 12 {
		return 0, false
	}
	b := []byte(s)
	sec, usec := binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint32(b[8:])
	boot := time.Unix(int64(sec), int64(usec)*1000) //nolint:gosec // G115: a time of this century
	d := time.Now().Round(0).Sub(boot)
	return d, d > 0
}
