package issues

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Milestone es un hito con su progreso.
type Milestone struct {
	ID          uuid.UUID
	Title       string
	Description string
	Due         *time.Time // día del vencimiento (sin hora)
	State       string     // open | closed
	Open        int
	Closed      int
}

// Total es cuántos issues tiene el hito.
func (m Milestone) Total() int { return m.Open + m.Closed }

// Percent es el avance: issues cerrados sobre el total, sin decimales.
func (m Milestone) Percent() int {
	if m.Total() == 0 {
		return 0
	}
	return m.Closed * 100 / m.Total()
}

// Overdue dice si el hito sigue abierto y su fecha ya pasó.
func (m Milestone) Overdue(now time.Time) bool {
	if m.State != "open" || m.Due == nil {
		return false
	}
	y, mo, d := now.Date()
	return m.Due.Before(time.Date(y, mo, d, 0, 0, 0, 0, m.Due.Location()))
}

// MilestoneInput es lo que se escribe para crear o editar un hito.
type MilestoneInput struct {
	Title       string
	Description string
	Due         string // AAAA-MM-DD o vacío
}

func (in MilestoneInput) clean() (title, desc string, due pgtype.Date, err error) {
	title = strings.TrimSpace(in.Title)
	if n := len([]rune(title)); n < 1 || n > 80 || strings.ContainsAny(title, "\",\r\n\t") {
		return "", "", due, ErrMilestoneTit
	}
	desc = strings.TrimSpace(in.Description)
	if len(desc) > conv.MaxBody {
		return "", "", due, conv.ErrTooLong
	}
	if d := strings.TrimSpace(in.Due); d != "" {
		t, perr := time.Parse("2006-01-02", d)
		if perr != nil {
			return "", "", due, ErrMilestoneDue
		}
		due = pgtype.Date{Time: t, Valid: true}
	}
	return title, desc, due, nil
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func milestoneOf(m store.Milestone, open, closed int64) Milestone {
	out := Milestone{ID: m.ID, Title: m.Title, Description: m.Description, State: m.State, Open: int(open), Closed: int(closed)}
	if m.DueOn.Valid {
		t := m.DueOn.Time
		out.Due = &t
	}
	return out
}

// Milestones lista los hitos del proyecto con su progreso: primero los abiertos, por fecha.
func (s *Service) Milestones(ctx context.Context, p conv.Project) ([]Milestone, error) {
	rows, err := s.q.ListMilestones(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Milestone, 0, len(rows))
	for _, r := range rows {
		out = append(out, milestoneOf(store.Milestone{ID: r.ID, ProjectID: r.ProjectID, Title: r.Title, Description: r.Description, DueOn: r.DueOn, State: r.State, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ClosedAt: r.ClosedAt}, r.OpenCount, r.ClosedCount))
	}
	return out, nil
}

// MilestoneByTitle busca un hito por su título (sin distinguir mayúsculas).
func (s *Service) MilestoneByTitle(ctx context.Context, p conv.Project, title string) (store.Milestone, error) {
	m, err := s.q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: p.ID, Lower: strings.TrimSpace(title)})
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrMilestone
	}
	return m, err
}

// CreateMilestone crea un hito.
func (s *Service) CreateMilestone(ctx context.Context, p conv.Project, actor conv.Actor, in MilestoneInput) (Milestone, error) {
	title, desc, due, err := in.clean()
	if err != nil {
		return Milestone{}, err
	}
	var m store.Milestone
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteComment, len(title)+len(desc)); err != nil {
			return err
		}
		var err error
		m, err = q.InsertMilestone(ctx, store.InsertMilestoneParams{ProjectID: p.ID, Title: title, Description: desc, DueOn: due, CreatedBy: actor.Name})
		return err
	})
	if isUnique(err) {
		return Milestone{}, ErrMilestoneDup
	} else if err != nil {
		return Milestone{}, err
	}
	return milestoneOf(m, 0, 0), nil
}

// UpdateMilestone edita título, descripción y fecha.
func (s *Service) UpdateMilestone(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, in MilestoneInput) error {
	title, desc, due, err := in.clean()
	if err != nil {
		return err
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteComment, len(title)+len(desc)); err != nil {
			return err
		}
		_, err := q.UpdateMilestone(ctx, store.UpdateMilestoneParams{ProjectID: p.ID, ID: id, Title: title, Description: desc, DueOn: due})
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrMilestone
	case isUnique(err):
		return ErrMilestoneDup
	}
	return err
}

// SetMilestoneOpen cierra o reabre un hito.
func (s *Service) SetMilestoneOpen(ctx context.Context, p conv.Project, id uuid.UUID, open bool) error {
	state := "closed"
	if open {
		state = "open"
	}
	if _, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id}); err != nil {
		return ErrMilestone
	}
	return s.q.SetMilestoneState(ctx, store.SetMilestoneStateParams{ProjectID: p.ID, ID: id, State: state})
}

// DeleteMilestone borra un hito; sus issues quedan sin hito.
func (s *Service) DeleteMilestone(ctx context.Context, p conv.Project, id uuid.UUID) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		m, err := q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMilestone
		} else if err != nil {
			return err
		}
		n, err := q.DeleteMilestone(ctx, store.DeleteMilestoneParams{ProjectID: p.ID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrMilestone
		}
		return s.conv.ReleaseIn(ctx, q, p.ID, uuid.Nil, len(m.Title)+len(m.Description))
	})
}

// SetMilestone pone o quita (id == nil) el hito de un issue.
func (s *Service) SetMilestone(ctx context.Context, p conv.Project, number int, actor conv.Actor, id *uuid.UUID) error {
	i, err := s.Load(ctx, p, number)
	if err != nil {
		return err
	}
	var title string
	if id != nil {
		m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: *id})
		if err != nil {
			return ErrMilestone
		}
		title = m.Title
	}
	if (id == nil && i.MilestoneID == nil) || (id != nil && i.MilestoneID != nil && *id == *i.MilestoneID) {
		return nil
	}
	if err := s.q.SetIssueMilestone(ctx, store.SetIssueMilestoneParams{ProjectID: p.ID, Number: int32(number), MilestoneID: id}); err != nil {
		return err
	}
	sub := Subject(p, number)
	if id == nil {
		return s.conv.RecordEvent(ctx, sub, actor, "demilestoned", map[string]any{"title": i.MilestoneTitle})
	}
	return s.conv.RecordEvent(ctx, sub, actor, "milestoned", map[string]any{"title": title})
}
