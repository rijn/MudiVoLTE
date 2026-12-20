//go:build !arm64

package dspvoice

// ClockUs has no counter to read on other CPUs.
func ClockUs() uint64 { return 0 }
