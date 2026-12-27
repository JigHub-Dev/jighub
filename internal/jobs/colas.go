package jobs

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// Lo que ve y puede mover quien administra el servidor cuando un trabajo de fondo se rindió (jighub admin colas).

// QueueCount es cuántos trabajos de una cola están en un estado y desde cuándo espera el más viejo.
type QueueCount struct {
	Queue, State string
	Jobs         int64
	Oldest       time.Time
}

// Discarded es un trabajo que agotó sus intentos. No lleva sus argumentos; del error se quitan las direcciones de correo.
type Discarded struct {
	ID        int64
	Kind      string
	Queue     string
	Attempts  int
	Finalized time.Time
	Error     string
}

// ErrNotDiscarded: el trabajo no existe o no está descartado.
var ErrNotDiscarded = errors.New("no hay un trabajo descartado con ese número") // idioma: no: terminal

// Queues cuenta los trabajos sin terminar y los descartados, por cola y estado.
func Queues(ctx context.Context, pool *pgxpool.Pool) ([]QueueCount, error) {
	rows, err := pool.Query(ctx, `SELECT queue, state::text, count(*), min(scheduled_at) FROM river_job
		WHERE state <> 'completed' AND state <> 'cancelled' GROUP BY 1, 2 ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[QueueCount])
}

// ListDiscarded devuelve los últimos trabajos descartados, de un tipo o de todos (kind vacío).
func ListDiscarded(ctx context.Context, pool *pgxpool.Pool, kind string, limit int) ([]Discarded, error) {
	rows, err := pool.Query(ctx, `SELECT id, kind, queue, attempt::int, coalesce(finalized_at, scheduled_at),
		coalesce(errors[array_upper(errors, 1)]->>'error', '') FROM river_job
		WHERE state = 'discarded' AND ($1 = '' OR kind = $1) ORDER BY id DESC LIMIT $2`, kind, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Discarded])
	for i := range out {
		out[i].Error = safeError(out[i].Error)
	}
	return out, err
}

var mailAddress = regexp.MustCompile(`[^\s<>"'(),;:]+@[^\s<>"'(),;:]+\.[^\s<>"'(),;:]+`)

// safeError deja un error en una línea corta, sin direcciones de correo ni caracteres que muevan la terminal.
func safeError(s string) string {
	s = mailAddress.ReplaceAllString(s, "«correo»") // idioma: no: terminal
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}

// Retry vuelve a poner en la cola un trabajo descartado.
func Retry(ctx context.Context, pool *pgxpool.Pool, id int64) error {
	var discarded bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM river_job WHERE id = $1 AND state = 'discarded')`, id).Scan(&discarded); err != nil {
		return err
	}
	if !discarded {
		return ErrNotDiscarded
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{}) // solo para mover trabajos: no ejecuta ninguno
	if err != nil {
		return err
	}
	_, err = client.JobRetry(ctx, id)
	return err
}
