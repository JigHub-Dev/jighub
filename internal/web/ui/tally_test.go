package ui

import "testing"

func TestTally(t *testing.T) {
	for n, want := range map[int]string{-1: "", 0: "", 1: "1", 99: "99", 100: "99+", 5000: "99+"} {
		if got := Tally(n); got != want {
			t.Errorf("Tally(%d) = %q, quiero %q", n, got, want)
		}
	}
}
