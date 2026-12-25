package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/obs"
)

// slowQuery es el umbral de «consulta lenta»: el mismo que `log_min_duration_statement` del compose.
const slowQuery = time.Second

var (
	queryDuration = obs.NewHistogram("jighub_db_query_duration_seconds", "Duración de las consultas SQL de jighub (incluye las de la cola River).", "", obs.LatencyBuckets)
	queryErrors   = obs.NewCounterVec("jighub_db_query_errors_total", "Consultas SQL que devolvieron error (sin contar «no hay filas»).", "kind")
	slowQueries   = obs.NewCounterVec("jighub_db_slow_queries_total", "Consultas SQL que tardaron más de 1 s.", "kind")
)

func init() {
	obs.Default.Register(queryDuration)
	obs.Default.Register(queryErrors)
	obs.Default.Register(slowQueries)
}

type traceKey struct{}

// queryTracer mide cada consulta del pool. No guarda el texto SQL ni los argumentos (llevan datos de usuarios): solo duración
// y una etiqueta gruesa (select, insert, update, delete, other) tomada de la primera palabra.
type queryTracer struct{}

func (queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, traceKey{}, traceStart{at: time.Now(), kind: sqlKind(data.SQL), writes: memoria(ctx) != nil && cambia(data.SQL)})
}

type traceStart struct {
	at     time.Time
	kind   string
	writes bool
}

func (queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	st, ok := ctx.Value(traceKey{}).(traceStart)
	if !ok {
		return
	}
	// Un INSERT, UPDATE o DELETE que no tocó ninguna fila no cambió nada.
	tag := data.CommandTag
	if st.writes && !(data.Err == nil && (tag.Insert() || tag.Update() || tag.Delete()) && tag.RowsAffected() == 0) {
		memoria(ctx).olvidar()
	}
	d := time.Since(st.at)
	queryDuration.Observe("", d)
	if d > slowQuery {
		slowQueries.Inc(st.kind)
	}
	if data.Err != nil && data.Err != pgx.ErrNoRows {
		queryErrors.Inc(st.kind)
	}
	noteFault(ctx, data.Err)
}

func sqlKind(q string) string {
	i := 0
	for i < len(q) && (q[i] == ' ' || q[i] == '\n' || q[i] == '\t' || q[i] == '\r') {
		i++
	}
	// sqlc antepone un comentario `-- name: X :one`.
	for i+1 < len(q) && q[i] == '-' && q[i+1] == '-' {
		for i < len(q) && q[i] != '\n' {
			i++
		}
		for i < len(q) && (q[i] == ' ' || q[i] == '\n' || q[i] == '\t' || q[i] == '\r') {
			i++
		}
	}
	j := i
	for j < len(q) && j-i < 8 && q[j] != ' ' && q[j] != '\n' && q[j] != '\t' && q[j] != '(' {
		j++
	}
	switch w := lower(q[i:j]); w {
	case "select", "insert", "update", "delete":
		return w
	}
	return "other"
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Lo que va en lote o por COPY también olvida lo que la petición recordaba.
func (queryTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}
func (queryTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (queryTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchEndData) {
	if m := memoria(ctx); m != nil {
		m.olvidar()
	}
}
func (queryTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	return ctx
}
func (queryTracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromEndData) {
	if m := memoria(ctx); m != nil {
		m.olvidar()
	}
}
