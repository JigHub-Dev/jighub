package db

// Con una transacción abierta no se pide otra conexión al pool: quien la tiene esperaría a otra que solo se libera cuando
// terminan las demás que están igual, y con tantas escrituras a la vez como conexiones nadie avanza, lecturas incluidas. Lo que
// se llama desde dentro (permisos, cupos, a quién avisar) no sabe de la transacción, así que ella viaja en el contexto y las
// consultas hechas con Joined van por su misma conexión.

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

type txKey struct{}

type openTx struct {
	tx     pgx.Tx
	scope  rls.Scope
	closed atomic.Bool
}

// WithTx devuelve el contexto de dentro de la transacción tx, que se abrió con ctx. end se llama al cerrarla: lo que aún lleve
// ese contexto vuelve a ir por el pool. El contexto es de una sola goroutine a la vez, como la transacción.
func WithTx(ctx context.Context, tx pgx.Tx) (context.Context, func()) {
	o := &openTx{tx: tx, scope: rls.From(ctx)}
	return context.WithValue(ctx, txKey{}, o), func() { o.closed.Store(true) }
}

// Seeing corre fn pudiendo ver, además, las filas de org: para comprobar algo de una organización distinta de la que se atiende.
// Con una transacción abierta en ctx va por ella, que se ensancha solo mientras dura fn: en modo mantenimiento la consulta
// pediría otra conexión con las filas de quien llama bloqueadas. Sin transacción, fn corre en mantenimiento, por lo que dice why.
func Seeing(ctx context.Context, org uuid.UUID, why string, fn func(context.Context) error) error {
	o, ok := ctx.Value(txKey{}).(*openTx)
	if !ok || o.closed.Load() {
		return fn(rls.Maintenance(ctx, why))
	}
	var before string
	if err := o.tx.QueryRow(ctx, "SELECT coalesce(current_setting('jighub.org_ids', true), '')").Scan(&before); err != nil {
		return err
	}
	wider := org.String()
	if before != "" {
		wider = before + "," + wider
	}
	const set = "SELECT set_config('jighub.org_ids', $1, true)"
	if _, err := o.tx.Exec(ctx, set, wider); err != nil {
		return err
	}
	err := fn(ctx)
	// Aunque ctx ya esté cancelado: la transacción no puede quedarse viendo de más.
	_, restore := o.tx.Exec(context.WithoutCancel(ctx), set, before)
	return errors.Join(err, restore)
}

// TxFrom es la transacción abierta que lleva ctx, si lleva una.
func TxFrom(ctx context.Context) (pgx.Tx, bool) {
	if o, ok := ctx.Value(txKey{}).(*openTx); ok && !o.closed.Load() {
		return o.tx, true
	}
	return nil, false
}

// Begin abre una transacción sin pedir una segunda conexión: si ctx ya lleva una, abre dentro de ella (SAVEPOINT).
func Begin(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) {
	if tx, ok := TxFrom(ctx); ok {
		return tx.Begin(ctx)
	}
	return pool.Begin(ctx)
}

// Joined es el pool para las consultas que pueden acabar llamándose desde dentro de una transacción (store.New(db.Joined(pool))).
type Joined struct{ Pool *pgxpool.Pool }

type conn interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// on es por dónde va una consulta con ctx. En el modo cloud la transacción no sirve si la consulta pide ver más organizaciones
// que las que ella ve (la seguridad por filas quedó fijada al abrirla): responderla dentro daría por inexistente lo que sí
// existe. Sin seguridad por filas (modo single) siempre sirve.
func (j Joined) on(ctx context.Context) conn {
	if o, ok := ctx.Value(txKey{}).(*openTx); ok && !o.closed.Load() && (o.scope.Covers(rls.From(ctx)) || !rls.Installed(j.Pool.Config())) {
		return o.tx
	}
	return j.Pool
}

func (j Joined) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return j.on(ctx).Exec(ctx, sql, args...)
}

func (j Joined) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if r := enLote(ctx, sql, args); r != nil {
		rows := r.consultar(ctx, j.on(ctx), sql, args)
		return rows, rows.Err()
	}
	return j.on(ctx).Query(ctx, sql, args...)
}

func (j Joined) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if r := enLote(ctx, sql, args); r != nil {
		return filaLote{r.consultar(ctx, j.on(ctx), sql, args)}
	}
	return j.on(ctx).QueryRow(ctx, sql, args...)
}
