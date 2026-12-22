package jigd

import (
	"context"
	"sync/atomic"
	"time"
)

// Timing cuenta las llamadas a jigd que hace una petición web y el tiempo que pasó esperándolas (sumado: si se hicieron en paralelo
// puede pasar del tiempo total). El registro de acceso lo publica como `jigd_n` y `jigd_ms`, para ver de un vistazo si una
// página lenta espera a jigd o gasta su tiempo en jighub (docs/RENDIMIENTO.md).
type Timing struct {
	n  atomic.Int64
	ns atomic.Int64
}

type timingKey struct{}

// WithTiming devuelve un contexto que acumula las llamadas a jigd en el Timing devuelto.
func WithTiming(ctx context.Context) (context.Context, *Timing) {
	t := &Timing{}
	return context.WithValue(ctx, timingKey{}, t), t
}

// Calls devuelve cuántas llamadas se hicieron y cuánto esperaron en total.
func (t *Timing) Calls() (int, time.Duration) { return int(t.n.Load()), time.Duration(t.ns.Load()) }

// start devuelve la función que cierra la medición de una llamada; sin Timing en el contexto no hace nada.
func timingStart(ctx context.Context) func() {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	if t == nil {
		return func() {}
	}
	t0 := time.Now()
	return func() { t.n.Add(1); t.ns.Add(int64(time.Since(t0))) }
}
