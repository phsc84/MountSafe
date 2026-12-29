package gui

import "testing"

// TestWatch: the end of a drive is reported, and the watching ends with the
// backup.
func TestWatch(t *testing.T) {
	lost, closed, calls := make(chan struct{}), make(chan struct{}), 0
	close(closed)
	watch(lost, closed, func() { calls++ })
	if calls != 0 {
		t.Error("a closed drive counts as lost")
	}
	close(lost)
	watch(lost, make(chan struct{}), func() { calls++ })
	if calls != 1 {
		t.Errorf("a lost drive was reported %d times", calls)
	}
}
