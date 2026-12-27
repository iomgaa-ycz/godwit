//go:build !race

package perf_test

const (
	raceEnabled     = false
	maxWholeAllocs  = 545
	maxWholeBytes   = 50 << 10
	maxStreamAllocs = 740
	maxStreamBytes  = 82 << 10
	maxHeldBytes    = 55 << 10
)
