package db

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Muchas lecturas tratan cualquier error como «no está» (la cuenta de la sesión, los permisos, la organización de la dirección),
// y con la base caída o sin conexiones libres eso acaba en un 404 o en mandar a entrar a quien ya había entrado. Por eso el
// trazador anota en el contexto de la petición que la base falló, y la web no afirma nada sobre lo pedido (web/dbfault.go).

type faultKey struct{}

type faults struct{ any, busy atomic.Bool }

// WatchFaults devuelve un contexto que anota los fallos de la base de las consultas hechas con él (o con sus derivados), y la
// función que dice si hubo alguno.
func WatchFaults(ctx context.Context) (context.Context, func() bool) {
	f := &faults{}
	return context.WithValue(ctx, faultKey{}, f), f.any.Load
}

// Busy dice si a alguna consulta de ctx (ver WatchFaults) no le tocó conexión en AcquireTimeout.
func Busy(ctx context.Context) bool {
	f, ok := ctx.Value(faultKey{}).(*faults)
	return ok && f.busy.Load()
}

// Tracer es el trazador de consultas y de conexiones del pool (Connect ya lo instala).
func Tracer() pgx.QueryTracer { return queryTracer{} }

// sinSitio es la última vez (Unix, ns) que PostgreSQL contestó que no le queda disco. Su disco no se ve desde jighub y puede
// ser otro que el de los datos: esto es lo que lo delata.
var sinSitio atomic.Int64

// DiskFullAt es cuándo PostgreSQL dijo por última vez que no le queda disco; cero, nunca desde que arrancó este proceso.
func DiskFullAt() time.Time {
	if at := sinSitio.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}

func noteDiskFull(err error) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "53100" { // disk_full
		sinSitio.Store(time.Now().UnixNano())
	}
}

func noteFault(ctx context.Context, err error) {
	noteDiskFull(err)
	if f, ok := ctx.Value(faultKey{}).(*faults); ok && isFault(err) {
		f.any.Store(true)
	}
}

// isFault separa «la base no pudo» de lo que es parte de funcionar: sin filas, la petición que se canceló, y los errores que
// provoca el dato pedido (una restricción, un valor mal formado, un choque entre transacciones).
func isFault(err error) bool {
	if err == nil || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, context.Canceled) {
		return false
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return true // red, pool cerrado o sin conexión libre a tiempo
	}
	switch pg.Code[:2] {
	case "08", "42", "53", "57", "58", "XX": // conexión, esquema o permisos, sin recursos, apagado o cancelado por la base, E/S, interno
		return true
	}
	return false
}

// AcquireTimeout es lo que se espera por una conexión libre del pool. Sin plazo, un pool agotado deja colgado para siempre todo
// lo que pide, lecturas incluidas. Es el plazo para conseguirla, no para usarla: la consulta o la transacción siguen con el
// contexto de quien las pidió.
const AcquireTimeout = 5 * time.Second

type acquireKey struct{}

type acquireWait struct {
	caller context.Context
	cancel context.CancelFunc
}

// TraceAcquireStart pone el plazo (pgxpool usa lo que devuelve solo para adquirir) y TraceAcquireEnd anota el fallo que no llega
// a ser una consulta: no hay conexión que entregar.
func (queryTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	limited, cancel := context.WithTimeout(ctx, AcquireTimeout)
	return context.WithValue(limited, acquireKey{}, acquireWait{caller: ctx, cancel: cancel})
}

func (queryTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	noteFault(ctx, data.Err)
	w, ok := ctx.Value(acquireKey{}).(acquireWait)
	if !ok {
		return
	}
	if errors.Is(data.Err, context.DeadlineExceeded) && w.caller.Err() == nil {
		if f, ok := ctx.Value(faultKey{}).(*faults); ok {
			f.busy.Store(true)
		}
	}
	w.cancel()
}
