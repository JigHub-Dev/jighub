// Package backoff calcula esperas con retroceso exponencial, tope y jitter para los bucles de fondo que deben sobrevivir a una
// caída de PostgreSQL o de jigd (supervisor de la cola, Watcher, mantenimiento).
package backoff

import (
	"context"
	"math/rand/v2"
	"time"
)

// Delay devuelve cuánto esperar antes del intento número attempt (0 es el primero): min·2^attempt con tope en max y un jitter
// de ±20 % para que varias réplicas no reintenten a la vez. Nunca baja de min/2 ni pasa de max.
func Delay(attempt int, min, max time.Duration) time.Duration {
	return jittered(Base(attempt, min, max), rand.Float64())
}

// Base es la espera sin jitter: min·2^attempt, con tope en max.
func Base(attempt int, min, max time.Duration) time.Duration {
	if min <= 0 {
		min = time.Second
	}
	if max < min {
		max = min
	}
	if attempt < 0 {
		attempt = 0
	}
	d := min
	for i := 0; i < attempt && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	return d
}

// jittered aplica el jitter: r en [0,1) lleva d a [0,8·d, 1,2·d).
func jittered(d time.Duration, r float64) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*r))
}

// Sleep espera d o hasta que ctx termine; devuelve false si terminó el contexto.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
