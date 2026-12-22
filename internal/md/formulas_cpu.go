//go:build linux || darwin

package md

import (
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// processorTime ejecuta f y dice cuánto procesador gastó en ella: el de su hilo, que no cuenta esperas ni el turno de
// otros procesos. El recolector de memoria, que corre en otros hilos, queda fuera (lo ve el tope del pintor).
func processorTime(f func()) time.Duration {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	from := threadClock()
	f()
	return threadClock() - from
}

func threadClock() time.Duration {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts) != nil {
		return time.Duration(time.Now().UnixNano())
	}
	return time.Duration(ts.Nano())
}
