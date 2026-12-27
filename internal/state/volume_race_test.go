//go:build race

package state

// The race detector makes the volume tests twenty times slower. The full volume
// runs without it.
const volumeYears = 1
