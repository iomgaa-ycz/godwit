//go:build race

package perf_test

const (
	raceEnabled     = true
	maxWholeAllocs  = 600
	maxWholeBytes   = 96 << 10
	maxStreamAllocs = 835
	maxStreamBytes  = 148 << 10
	maxHeldBytes    = 55 << 10
)
