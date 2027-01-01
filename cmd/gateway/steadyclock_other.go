//go:build !linux && !darwin

package main

import "time"

func sinceBoot() (time.Duration, bool) { return 0, false }
