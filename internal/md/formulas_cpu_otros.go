//go:build !linux && !darwin

package md

import "time"

// processorTime sin reloj de hilo cuenta el de pared: con la máquina cargada salen menos fórmulas.
func processorTime(f func()) time.Duration {
	from := time.Now()
	f()
	return time.Since(from)
}
