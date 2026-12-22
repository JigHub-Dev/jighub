package api

import (
	"fmt"
	"testing"
	"time"
)

// Muchas direcciones distintas dentro de la misma ventana (ninguna clave vencida) no hacen crecer el limitador sin fin.
func TestLimiterBucketsAreCapped(t *testing.T) {
	l := newLimiter(time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := range 3 * maxBuckets {
		l.take(fmt.Sprintf("ip:%d", i), 10)
		if len(l.m) > maxBuckets {
			t.Fatalf("claves: %d, tope %d", len(l.m), maxBuckets)
		}
	}
}

// Al llenarse se barren las vencidas y las vigentes siguen contando.
func TestLimiterSweepKeepsLiveBuckets(t *testing.T) {
	l := newLimiter(time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := range maxBuckets - 10 {
		l.take(fmt.Sprintf("vieja:%d", i), 10)
	}
	now = now.Add(2 * time.Minute)
	for i := range 10 {
		l.take(fmt.Sprintf("viva:%d", i), 1)
	}
	l.take("nueva", 1)
	if len(l.m) != 11 {
		t.Fatalf("claves tras barrer: %d, quería 11", len(l.m))
	}
	if _, _, ok := l.take("viva:0", 1); ok {
		t.Error("el barrido perdió la cuenta de una clave vigente")
	}
}
