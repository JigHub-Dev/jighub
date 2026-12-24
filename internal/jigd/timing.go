package jigd

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// Timing cuenta las llamadas a jigd que hace una petición web y el tiempo que pasó esperándolas (sumado: si se hicieron en paralelo
// puede pasar del tiempo total). El registro de acceso lo publica como `jigd_n` y `jigd_ms`, para ver de un vistazo si una
// página lenta espera a jigd o gasta su tiempo en jighub (docs/RENDIMIENTO.md).
type Timing struct {
	n  atomic.Int64
	ns atomic.Int64
	// hung es cuándo una llamada de esta petición agotó su plazo entero sin respuesta (UnixNano).
	hung atomic.Int64
	// unanswered es el fallo de una llamada que se quedó sin jigd, para que un «fallo nuestro» de esta petición lo diga.
	unanswered atomic.Pointer[error]
	// unsent y reached: alguna llamada se quedó sin conexión y alguna pudo llegar a jigd.
	unsent, reached atomic.Bool
}

// noteSent apunta si la petición de una llamada pudo llegar a jigd.
func noteSent(ctx context.Context, err error) {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	switch {
	case t == nil:
	case NeverSent(err):
		t.unsent.Store(true)
	default:
		t.reached.Store(true)
	}
}

// NothingSent dice que jigd no estaba y que de esta petición no le llegó nada: no pudo aplicar ninguna escritura.
func NothingSent(ctx context.Context) bool {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	return t != nil && t.unsent.Load() && !t.reached.Load()
}

// noteUnanswered apunta un fallo por no tener a jigd. El de una escritura que pudo quedar hecha manda sobre los demás.
func noteUnanswered(ctx context.Context, err error) {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	if t == nil || !errors.Is(err, ErrUnavailable) && !MaybeDone(err) {
		return
	}
	if MaybeDone(err) {
		t.unanswered.Store(&err)
		return
	}
	t.unanswered.CompareAndSwap(nil, &err)
}

// stalled dice que jigd no está contestando a nadie: hace un momento una llamada agotó su plazo y en todo ese rato no llegó
// ninguna respuesta. Lo de la petición no basta: varias peticiones comparten una misma carga, y la que esperaba la de otra
// volvía a preguntar y a esperar, una tras otra.
func (c *Client) stalled() bool {
	at := c.stalledAt.Load()
	return c.answered.Load() < at && time.Since(time.Unix(0, at)) < hungFor
}

// noteStall apunta una llamada empezada en t0 que agotó su plazo d. Si entretanto jigd contestó a otra, solo tardaba esa.
func (c *Client) noteStall(t0 time.Time, d time.Duration) {
	if spent(t0, d) && c.answered.Load() < t0.UnixNano() {
		c.stalledAt.Store(time.Now().UnixNano())
	}
}

// Unanswered devuelve el fallo de jigd que explica que esta petición haya salido mal, o nil. Lo usan las respuestas de error de
// la web y de la API: un corte a media operación no es «un fallo de jighub» y hay que decir si pudo quedar hecha.
func Unanswered(ctx context.Context) error {
	if t, _ := ctx.Value(timingKey{}).(*Timing); t != nil {
		if p := t.unanswered.Load(); p != nil {
			return *p
		}
	}
	return nil
}

// hungFor es cuánto se cree a una llamada que agotó su plazo: las lecturas que la misma petición pide a continuación fallan al
// momento. Una página hace varias seguidas y, con jigd sin contestar, esperarlas una a una la dejaba colgada minutos. Caduca
// porque hay peticiones que duran (un flujo en vivo) y jigd puede haber vuelto.
const hungFor = 5 * time.Second

func hung(ctx context.Context) bool {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	return t != nil && time.Since(time.Unix(0, t.hung.Load())) < hungFor
}

// spent dice que desde t0 pasó (casi) el plazo entero: quien llama suele poner el mismo, empezado un instante antes.
func spent(t0 time.Time, d time.Duration) bool { return time.Since(t0) >= d-d/10 }

// noteHung apunta que una llamada empezada en t0 agotó su plazo d sin respuesta. Un plazo más corto de quien llama no cuenta.
func noteHung(ctx context.Context, t0 time.Time, d time.Duration) {
	if t, _ := ctx.Value(timingKey{}).(*Timing); t != nil && spent(t0, d) {
		t.hung.Store(time.Now().UnixNano())
	}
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
