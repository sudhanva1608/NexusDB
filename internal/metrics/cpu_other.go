//go:build !windows && !linux && !darwin && !freebsd

package metrics

import "time"

func processCPU() (time.Duration, bool) { return 0, false }
