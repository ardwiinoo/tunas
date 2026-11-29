//go:build race

package overlay

// The race detector adds allocations of its own: the allocation gate only runs without it.
const raceEnabled = true
