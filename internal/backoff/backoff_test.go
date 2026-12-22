package backoff

import (
	"context"
	"testing"
	"time"
)

func TestBaseDoublesAndCaps(t *testing.T) {
	min, max := time.Second, 30*time.Second
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 30}
	for i, w := range want {
		if got := Base(i, min, max); got != w*time.Second {
			t.Errorf("intento %d: %v, esperaba %v", i, got, w*time.Second)
		}
	}
	if got := Base(-3, min, max); got != min {
		t.Errorf("intento negativo: %v", got)
	}
	if got := Base(1000, min, max); got != max {
		t.Errorf("intento enorme: %v", got)
	}
}

func TestDelayJitterStaysInRange(t *testing.T) {
	for i := 0; i < 200; i++ {
		d := Delay(3, time.Second, time.Minute) // base 8 s
		if d < 6400*time.Millisecond || d > 9600*time.Millisecond {
			t.Fatalf("fuera de rango: %v", d)
		}
	}
	if jittered(10*time.Second, 0) != 8*time.Second || jittered(10*time.Second, 0.5) != 10*time.Second {
		t.Error("el jitter no es ±20 % alrededor de la base")
	}
}

func TestSleepStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Sleep(ctx, time.Hour) {
		t.Error("Sleep debía devolver false con el contexto cancelado")
	}
	if !Sleep(context.Background(), time.Millisecond) {
		t.Error("Sleep debía devolver true")
	}
}
