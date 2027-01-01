package main

import (
	"os"
	"strings"
	"time"
)

// sinceBoot reads /proc/uptime, which counts sleep and does not follow the wall clock.
func sinceBoot() (time.Duration, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(string(b), " ")
	d, err := time.ParseDuration(first + "s")
	return d, err == nil && d > 0
}
