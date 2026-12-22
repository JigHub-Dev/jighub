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
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/store"
)

const (
	// MaxPerUser es cuántas respuestas guardadas puede tener una persona.
	MaxPerUser = 50
	// MaxTitle y MaxBody son los largos máximos, en caracteres.
	MaxTitle = 60
	MaxBody  = 4000
)

var (
	ErrTitle    = errors.New("el título debe tener entre 1 y 60 caracteres")
	ErrBody     = errors.New("el texto debe tener entre 1 y 4000 caracteres")
	ErrTaken    = errors.New("ya tienes una respuesta guardada con ese título")
	ErrLimit    = errors.New("llegaste al máximo de 50 respuestas guardadas: borra alguna para crear otra")
	ErrNotFound = errors.New("esa respuesta guardada no existe")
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
type Service struct{ q store.Querier }

// New arma el servicio.
func New(q store.Querier) *Service { return &Service{q: q} }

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
	r, err := s.q.CreateSavedReply(ctx, store.CreateSavedReplyParams{UserID: user, Title: title, Body: body, MaxTotal: MaxPerUser})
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

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
