package restic

import "time"

// restoreElapsedMillis never falls back to wall-clock subtraction. Only the
// private fresh execution carries began; reopened historical handles do not.
func restoreElapsedMillis(began, now time.Time) (int64, bool, error) {
	if began.IsZero() {
		return 0, false, nil
	}
	// Round(0) removes a Time's monotonic reading without changing its wall time.
	if began == began.Round(0) || now == now.Round(0) {
		return 0, false, ErrUncertain
	}
	elapsed := now.Sub(began)
	if elapsed < 0 || elapsed > 7*24*time.Hour {
		return 0, false, ErrUncertain
	}
	return elapsed.Milliseconds(), true, nil
}
