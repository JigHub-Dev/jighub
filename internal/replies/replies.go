// Package replies son las respuestas guardadas de una persona: textos que reutiliza al comentar en issues y propuestas, como las
// «saved replies» de GitHub. Son de la persona, no de una organización: se administran en Ajustes → Respuestas y por la API
// (`/api/v1/user/saved-replies`), y los cuadros de comentario las ofrecen en un selector (docs/ISSUES.md, «Respuestas guardadas»).
package replies

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxPerUser es cuántas respuestas guardadas puede tener una persona.
	MaxPerUser = 50
	// MaxTitle y MaxBody son los largos máximos, en caracteres.
	MaxTitle = 60
	MaxBody  = 4000
)

var (
	ErrTitle    = idioma.NuevoError(textos.ProyectoBaseBRespuestaTitulo)
	ErrBody     = idioma.NuevoError(textos.ProyectoBaseBRespuestaTexto)
	ErrTaken    = idioma.NuevoError(textos.ProyectoBaseBRespuestaRepetida)
	ErrLimit    = idioma.NuevoError(textos.ProyectoBaseBRespuestaTope)
	ErrNotFound = idioma.NuevoError(textos.ProyectoBaseBRespuestaNoExiste)
)

// Reply es una respuesta guardada.
type Reply struct {
	ID        uuid.UUID
	Title     string
	Body      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Service administra las respuestas guardadas.
type Service struct {
	q    store.Querier
	pool *pgxpool.Pool
}

// New arma el servicio. Las altas van por una transacción de pool, que es donde se cuenta el tope.
func New(q store.Querier, pool *pgxpool.Pool) *Service { return &Service{q: q, pool: pool} }

// enOrden corre una alta después de las demás de la misma clave: el tope se cuenta dentro de la sentencia, y dos a la vez
// contarían lo mismo.
func (s *Service) enOrden(ctx context.Context, key string, alta func(store.Querier) error) error {
	if s.pool == nil {
		return alta(s.q)
	}
	tx, err := db.Begin(ctx, s.pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key); err != nil {
		return err
	}
	if err := alta(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Clean recorta y valida un título y un texto. El texto conserva sus saltos de línea y su sangría; solo se le quitan los
// espacios y saltos del principio y del final.
func Clean(title, body string) (string, string, error) {
	title = strings.Join(strings.Fields(title), " ")
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if n := utf8.RuneCountInString(title); n < 1 || n > MaxTitle {
		return "", "", ErrTitle
	}
	if n := utf8.RuneCountInString(body); n < 1 || n > MaxBody {
		return "", "", ErrBody
	}
	return title, body, nil
}

func view(r store.SavedReply) Reply {
	return Reply{ID: r.ID, Title: r.Title, Body: r.Body, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
}

// List devuelve las respuestas de la persona, por título.
func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Reply, error) {
	rows, err := s.q.ListSavedReplies(ctx, user)
	if err != nil {
		return nil, err
	}
	out := make([]Reply, 0, len(rows))
	for _, r := range rows {
		out = append(out, view(r))
	}
	return out, nil
}

// Get lee una respuesta de la persona; la de otra persona no existe.
func (s *Service) Get(ctx context.Context, user, id uuid.UUID) (Reply, error) {
	r, err := s.q.GetSavedReply(ctx, store.GetSavedReplyParams{ID: id, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return Reply{}, ErrNotFound
	} else if err != nil {
		return Reply{}, err
	}
	return view(r), nil
}

// Create guarda una respuesta nueva. Con 50 ya guardadas responde ErrLimit.
func (s *Service) Create(ctx context.Context, user uuid.UUID, title, body string) (Reply, error) {
	title, body, err := Clean(title, body)
	if err != nil {
		return Reply{}, err
	}
	var r store.SavedReply
	err = s.enOrden(ctx, "respuestas:"+user.String(), func(q store.Querier) (err error) {
		r, err = q.CreateSavedReply(ctx, store.CreateSavedReplyParams{UserID: user, Title: title, Body: body, MaxTotal: MaxPerUser})
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Reply{}, ErrLimit
	case isUnique(err):
		return Reply{}, ErrTaken
	case err != nil:
		return Reply{}, err
	}
	return view(r), nil
}

// Update cambia el título y el texto de una respuesta de la persona.
func (s *Service) Update(ctx context.Context, user, id uuid.UUID, title, body string) (Reply, error) {
	title, body, err := Clean(title, body)
	if err != nil {
		return Reply{}, err
	}
	r, err := s.q.UpdateSavedReply(ctx, store.UpdateSavedReplyParams{ID: id, UserID: user, Title: title, Body: body})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Reply{}, ErrNotFound
	case isUnique(err):
		return Reply{}, ErrTaken
	case err != nil:
		return Reply{}, err
	}
	return view(r), nil
}

// Patch cambia solo lo que llega (nil se queda): otra edición a la vez no repone lo que no mandó.
func (s *Service) Patch(ctx context.Context, user, id uuid.UUID, title, body *string) (Reply, error) {
	var out Reply
	err := s.enOrden(ctx, "respuestas:"+user.String(), func(q store.Querier) (err error) {
		locked := *s
		locked.q = q
		cur, err := locked.Get(ctx, user, id)
		if err != nil {
			return err
		}
		if title != nil {
			cur.Title = *title
		}
		if body != nil {
			cur.Body = *body
		}
		out, err = locked.Update(ctx, user, id, cur.Title, cur.Body)
		return err
	})
	return out, err
}

// Delete borra una respuesta de la persona.
func (s *Service) Delete(ctx context.Context, user, id uuid.UUID) error {
	n, err := s.q.DeleteSavedReply(ctx, store.DeleteSavedReplyParams{ID: id, UserID: user})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func isUnique(err error) bool { return store.IsUnique(err) }
