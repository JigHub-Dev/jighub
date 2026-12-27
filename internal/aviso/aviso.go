// Package aviso es el aviso de la instalación: un texto corto de quien la administra (mantenimiento, corte, novedad) que se
// enseña arriba de las páginas entre su inicio y su fin. Hay uno como mucho: publicar otro lo sustituye.
package aviso

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// MaxText es lo más largo que puede ser el texto, en caracteres.
const MaxText = 300

// Announcement es el aviso tal como está guardado.
type Announcement struct {
	ID           uuid.UUID // cambia cada vez que se publica: es lo que recuerda un navegador al cerrarlo
	Text         string
	Starts, Ends time.Time
	Incident     *uuid.UUID // nil: no habla de ningún incidente
}

// ActiveAt dice si en ese momento se enseña.
func (a Announcement) ActiveAt(t time.Time) bool { return !t.Before(a.Starts) && t.Before(a.Ends) }

var (
	errEmpty    = idioma.NuevoError(textos.EnjambreAgentesAvisoVacio)
	errLong     = idioma.NuevoError(textos.EnjambreAgentesAvisoLargo(MaxText))
	errNoEnd    = idioma.NuevoError(textos.EnjambreAgentesAvisoSinFinal)
	errEndOrder = idioma.NuevoError(textos.EnjambreAgentesAvisoFinal)
	errPast     = idioma.NuevoError(textos.EnjambreAgentesAvisoPasado)
)

// Check limpia el texto (plano y en una línea, como los incidentes) y dice por qué no se puede publicar.
func Check(text string, starts, ends, now time.Time) (string, error) {
	text = estado.CleanTitle(text)
	switch {
	case text == "":
		return "", errEmpty
	case utf8.RuneCountInString(text) > MaxText:
		return "", errLong
	case ends.IsZero():
		return "", errNoEnd
	case !ends.After(starts):
		return "", errEndOrder
	case !ends.After(now):
		return "", errPast
	}
	return text, nil
}

// DB es lo que se necesita de un pool o de una transacción.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Put guarda el aviso en lugar del que hubiera y devuelve su identificador nuevo. El texto ya viene de Check.
func Put(ctx context.Context, db DB, a Announcement, author *uuid.UUID) (id uuid.UUID, err error) {
	err = db.QueryRow(ctx, `
		INSERT INTO instance_announcement (body, starts_at, ends_at, incident_id, author_id) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (only_one) DO UPDATE SET id = excluded.id, body = excluded.body, starts_at = excluded.starts_at,
			ends_at = excluded.ends_at, incident_id = excluded.incident_id, author_id = excluded.author_id, created_at = now()
		RETURNING id`, a.Text, a.Starts, a.Ends, a.Incident, author).Scan(&id)
	return id, err
}

// Clear quita el aviso. Dice si había uno.
func Clear(ctx context.Context, db DB) (bool, error) {
	tag, err := db.Exec(ctx, `DELETE FROM instance_announcement`)
	return tag.RowsAffected() > 0, err
}

// Read lee el aviso guardado, esté o no a la vista; ok en false si no hay ninguno.
func Read(ctx context.Context, db DB) (a Announcement, ok bool, err error) {
	err = db.QueryRow(ctx, `SELECT id, body, starts_at, ends_at, incident_id FROM instance_announcement`).
		Scan(&a.ID, &a.Text, &a.Starts, &a.Ends, &a.Incident)
	if errors.Is(err, pgx.ErrNoRows) {
		return Announcement{}, false, nil
	}
	return a, err == nil, err
}

// Incident es un incidente que se puede enlazar.
type Incident struct {
	ID     uuid.UUID
	Title  string
	Closed bool
}

// Incidents son los abiertos y los últimos cerrados, para elegir en el formulario.
func Incidents(ctx context.Context, pool *pgxpool.Pool) ([]Incident, error) {
	rows, err := pool.Query(ctx, `SELECT id, title, closed_at IS NOT NULL FROM service_incidents
		ORDER BY closed_at DESC NULLS FIRST, opened_at DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Incident])
}

const (
	// ttl es cuánto tarda, como mucho, en notarse un cambio hecho fuera de este proceso.
	ttl     = 15 * time.Second
	timeout = 2 * time.Second
)

// Shown es lo que hay que pintar ahora.
type Shown struct {
	Announcement
	// StatusLink: habla de un incidente y la página de estado está publicada.
	StatusLink bool
}

type row struct {
	a         Announcement
	found     bool
	published string // ajuste de la página de estado; vacío: lo que diga el modo
}

// Board recuerda el aviso unos segundos: pintar una página no cuesta una consulta.
type Board struct {
	pool          *pgxpool.Pool
	defaultStatus bool
	now           func() time.Time

	mu      sync.Mutex
	checked time.Time
	last    row
}

// NewBoard arma la memoria; defaultStatus es si la página de estado está publicada cuando nadie lo ha decidido.
func NewBoard(pool *pgxpool.Pool, defaultStatus bool) *Board {
	return &Board{pool: pool, defaultStatus: defaultStatus, now: time.Now}
}

// Invalidate hace que la próxima página vuelva a leer (tras un cambio hecho en este proceso).
func (b *Board) Invalidate() {
	b.mu.Lock()
	b.checked = time.Time{}
	b.mu.Unlock()
}

// Current es el aviso que toca enseñar ahora, si hay uno. El inicio y el fin se miran en cada llamada, no al leer.
func (b *Board) Current() (Shown, bool) {
	if b == nil {
		return Shown{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if b.checked.IsZero() || now.Sub(b.checked) >= ttl {
		b.checked = now
		// Contexto propio: un fallo aquí no puede convertir en error la página que se está pintando.
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if next, err := b.read(ctx); err != nil {
			slog.Warn("aviso de la instalación: no se pudo leer", "error", err) // se mantiene lo último leído
		} else {
			b.last = next
		}
	}
	if !b.last.found || !b.last.a.ActiveAt(now) {
		return Shown{}, false
	}
	published := b.defaultStatus
	if b.last.published != "" {
		published = b.last.published == "true"
	}
	return Shown{Announcement: b.last.a, StatusLink: published && b.last.a.Incident != nil}, true
}

func (b *Board) read(ctx context.Context) (r row, err error) {
	err = b.pool.QueryRow(ctx, `SELECT id, body, starts_at, ends_at, incident_id,
		coalesce((SELECT value FROM instance_settings WHERE key = $1), '') FROM instance_announcement`, estado.SettingPublic).
		Scan(&r.a.ID, &r.a.Text, &r.a.Starts, &r.a.Ends, &r.a.Incident, &r.published)
	if errors.Is(err, pgx.ErrNoRows) {
		return row{}, nil
	}
	r.found = err == nil
	return r, err
}
