package live

import (
	"testing"
	"time"
)

func TestStepDelayGrowsWithFailuresAndIsCapped(t *testing.T) {
	every := 3 * time.Second
	if got := stepDelay(every, 0); got != every {
		t.Fatalf("sin fallos debe ser la espera normal: %v", got)
	}
	prev := every
	for fails := 1; fails <= 12; fails++ {
		got := stepDelay(every, fails)
		if got < every {
			t.Fatalf("fallos=%d: %v es menor que la espera normal", fails, got)
		}
		if got > maxStepBackoff*12/10 { // tope más el 20 % de jitter
			t.Fatalf("fallos=%d: %v pasa del tope %v", fails, got, maxStepBackoff)
		}
		prev = got
	}
	if prev < maxStepBackoff*8/10 {
		t.Errorf("tras 12 fallos debía estar en el tope (±20 %%): %v", prev)
	}
	// Una espera normal mayor que el tope no se acorta.
	if got := stepDelay(2*time.Minute, 3); got < 2*time.Minute {
		t.Errorf("no debe acortar la espera normal: %v", got)
	}
}

func TestListDelay(t *testing.T) {
	if got := listDelay(0); got != 30*time.Second {
		t.Errorf("sin fallos: %v", got)
	}
	for fails := 1; fails <= 20; fails++ {
		if got := listDelay(fails); got < 4*time.Second || got > 144*time.Second {
			t.Errorf("fallos=%d: %v fuera de rango", fails, got)
		}
	}
}

func TestLogStreakOnlyOnPowersOfTwo(t *testing.T) {
	var got []int
	for n := 0; n <= 20; n++ {
		if logStreak(n) {
			got = append(got, n)
		}
	}
	want := []int{1, 2, 4, 8, 16}
	if len(got) != len(want) {
		t.Fatalf("registra %v, esperaba %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registra %v, esperaba %v", got, want)
		}
	}
}
