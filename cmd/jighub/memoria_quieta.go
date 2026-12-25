package main

import (
	"context"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

const (
	quietEvery = time.Minute
	quietAlloc = 8 << 20  // reservando menos que esto en un minuto, el servidor está quieto
	quietOver  = 16 << 20 // y se devuelve la memoria solo si hay de más al menos esto
)

// devolverMemoria devuelve al sistema lo que el servidor ocupa de más cuando nadie lo usa: Go deja crecer el montón hasta el
// doble de lo vivo y lo que quedó de una hora de trabajo no se iría hasta mucho después. Con trabajo no hace nada.
func devolverMemoria(ctx context.Context) {
	t := time.NewTicker(quietEvery)
	defer t.Stop()
	last := leerMemoria().allocs
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		m := leerMemoria()
		if sobraMemoria(m, m.allocs-last) {
			debug.FreeOSMemory()
		}
		last = m.allocs
	}
}

type memoria struct {
	allocs uint64 // reservado desde el arranque
	live   uint64 // vivo en la última recolección
	held   uint64 // del montón, sin devolver al sistema
}

func sobraMemoria(m memoria, allocated uint64) bool {
	return allocated < quietAlloc && m.held > m.live+quietOver
}

func leerMemoria() memoria {
	s := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}, {Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"}, {Name: "/memory/classes/heap/free:bytes"}}
	metrics.Read(s)
	return memoria{allocs: s[0].Value.Uint64(), live: s[1].Value.Uint64(), held: s[2].Value.Uint64() + s[3].Value.Uint64() + s[4].Value.Uint64()}
}
