// Package recordatorios es «recuérdame esta conversación»: un aviso propio que aparece en «Para mirar» a la hora elegida.
// Quien llama comprueba que la persona puede ver la conversación. El aviso no copia texto de ella: solo dice cuál es.
package recordatorios

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

var (
	ErrWhen     = errors.New("cuándo es «1h», «manana», «semana», una fecha (AAAA-MM-DD o RFC 3339) de aquí a un año")
	ErrNotFound = errors.New("no hay ningún recordatorio puesto")
)

// Target es la conversación y cómo se llega a ella.
type Target struct {
	Org, Project string // slugs
	Sub          conv.Subject
}

func (t Target) label() string {
	switch t.Sub.Kind {
	case "proposal":
		return "propuesta #" + t.Sub.Key
	case "discussion":
		return "discusión #" + t.Sub.Key
	}
	return "issue #" + t.Sub.Key
}

func (t Target) href() string {
	part := "issues"
	switch t.Sub.Kind {
	case "proposal":
		part = "propuestas"
	case "discussion":
		part = "discusiones"
	}
	return "/" + t.Org + "/" + t.Project + "/" + part + "/" + t.Sub.Key
}

// When lee la hora pedida: las opciones de posponer, un día (a las 9) o una hora exacta. Futura y de aquí a un año.
func When(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	at, ok := notify.SnoozeAt(s, now)
	if !ok {
		if d, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
			at = d.Add(9 * time.Hour)
		} else if d, err := time.Parse(time.RFC3339, s); err == nil {
			at = d
		} else {
			return time.Time{}, ErrWhen
		}
	}
	if !at.After(now) || at.After(now.AddDate(1, 0, 0)) {
		return time.Time{}, ErrWhen
	}
	return at, nil
}

// Service pone, lee y quita recordatorios.
type Service struct{ q store.Querier }

// New arma el servicio.
func New(q store.Querier) *Service { return &Service{q: q} }

// Set pone el recordatorio en lugar del que hubiera.
func (s *Service) Set(ctx context.Context, user uuid.UUID, t Target, at time.Time) error {
	if _, err := s.q.DeletePendingReminder(ctx, store.DeletePendingReminderParams{UserID: user, ProjectID: t.Sub.Project.ID, Subject: t.label()}); err != nil {
		return err
	}
	return s.q.InsertReminder(ctx, store.InsertReminderParams{UserID: user, ProjectID: t.Sub.Project.ID, Subject: t.label(),
		Title: fmt.Sprintf("Recordatorio: %s de %s/%s", t.label(), t.Org, t.Project), Href: t.href(),
		At: pgTime(at)})
}

// Get es cuándo volverá; cero si no hay ninguno por venir.
func (s *Service) Get(ctx context.Context, user uuid.UUID, t Target) (time.Time, error) {
	at, err := s.q.GetPendingReminder(ctx, store.GetPendingReminderParams{UserID: user, ProjectID: t.Sub.Project.ID, Subject: t.label()})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	} else if err != nil {
		return time.Time{}, err
	}
	return at.Time, nil
}

// Cancel quita el que haya sin cerrar.
func (s *Service) Cancel(ctx context.Context, user uuid.UUID, t Target) error {
	n, err := s.q.DeletePendingReminder(ctx, store.DeletePendingReminderParams{UserID: user, ProjectID: t.Sub.Project.ID, Subject: t.label()})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
