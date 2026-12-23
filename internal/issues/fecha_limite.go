package issues

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Fecha límite de un issue: un día (AAAA-MM-DD, en UTC), sin hora. Está vencido el que sigue abierto pasado ese día.

// NoDue es el valor de Query.Dated para los que no tienen fecha límite (`sin:vencimiento`).
const NoDue = "ninguno"

// ErrDue: la fecha límite no es un día que se entienda.
var ErrDue = errors.New("issues: la fecha límite es un día AAAA-MM-DD")

// ParseDue lee una fecha límite escrita por una persona o un agente. Vacío: sin fecha.
func ParseDue(text string) (pgtype.Date, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return pgtype.Date{}, nil
	}
	t, ok := day(text)
	if !ok {
		return pgtype.Date{}, ErrDue
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

func dueText(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.Format(time.DateOnly)
}

// QuietDue es la fecha de la que no hay que avisar en un issue importado con due: la suya si ya es hoy, mañana o pasada (la
// pasada de avisos la daría en cuanto entrara, y importar no crea avisos); con una más lejana no hay nada que callar.
func QuietDue(due pgtype.Date, now time.Time) pgtype.Date {
	if due.Valid && !due.Time.After(now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)) {
		return due
	}
	return pgtype.Date{}
}

// Overdue dice si el issue sigue abierto pasado el día de su fecha límite.
func (i Issue) Overdue(now time.Time) bool {
	return i.State == "open" && i.Due != "" && i.Due < now.UTC().Format(time.DateOnly)
}

// SetDue pone o quita (vacío) la fecha límite de un issue y deja su evento en la línea de tiempo.
func (s *Service) SetDue(ctx context.Context, p conv.Project, number int, actor conv.Actor, text string) error {
	v, err := ParseDue(text)
	if err != nil {
		return err
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	to := dueText(v)
	if old.Due == to {
		return nil
	}
	if _, err := s.q.SetIssueDue(ctx, store.SetIssueDueParams{ProjectID: p.ID, Number: int32(number), DueOn: v}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "due", map[string]any{"from": old.Due, "to": to})
}

// UsesDue dice si la búsqueda filtra por la fecha límite.
func (q Query) UsesDue() bool { return q.Overdue || q.Dated != "" || !q.Due.IsZero() }

// MatchDue es el filtro por fecha límite de quien busca en memoria (los tableros). due es AAAA-MM-DD o vacío.
func (q Query) MatchDue(due string, open bool, today time.Time) bool {
	if q.Dated == "*" && due == "" || q.Dated == NoDue && due != "" {
		return false
	}
	if q.Overdue && (!open || due == "" || due >= today.UTC().Format(time.DateOnly)) {
		return false
	}
	t, _ := day(due)
	return q.Due.Has(t)
}
