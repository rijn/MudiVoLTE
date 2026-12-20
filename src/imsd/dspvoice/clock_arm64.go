package dspvoice

// counter reads the CPU's virtual counter and its frequency.
func counter() (ticks, freq uint64)

// ClockUs is the time in microseconds on the clock the DSP schedules frames
// by: the CPU's virtual counter. Zero means the counter cannot be read.
func ClockUs() uint64 {
	t, f := counter()
	if f == 0 {
		return 0
	}
	return t/f*1_000_000 + t%f*1_000_000/f
}
