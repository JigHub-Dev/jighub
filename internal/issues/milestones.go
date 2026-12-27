package issues

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Milestone es un hito con su progreso.
type Milestone struct {
	ID          uuid.UUID
	Title       string
	Description string
	Due         *time.Time // día del vencimiento (sin hora)
	State       string     // open | closed
	ClosedAt    *time.Time // cuándo se cerró; nil si está abierto o no consta
	Open        int
	Closed      int
	// Estimaciones (estimaciones.go), solo si el proyecto estima: puntos de todas sus issues, los de las cerradas y cuántas
	// abiertas están sin estimar.
	Estimates   bool
	PointsTotal int
	PointsDone  int
	Unestimated int
}

// PointsText es lo hecho en puntos: «12 de 20 puntos · 2 abiertas sin estimar». Vacío si no hay nada que decir.
func (m Milestone) PointsText() string { return m.PointsTextIn(textos.IssuesEEspanol()) }

// PointsTextIn es PointsText en el idioma de ctx.
func (m Milestone) PointsTextIn(ctx context.Context) string {
	if !m.Estimates || m.PointsTotal == 0 && (m.Unestimated == 0 || m.Total() == 0) {
		return ""
	}
	t := textos.IssuesEPuntos.T(ctx, m.PointsDone, m.PointsTotal)
	if m.Unestimated > 0 {
		t += " · " + textos.IssuesESinEstimar.T(ctx, m.Unestimated)
	}
	return t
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
	if n := len([]rune(title)); n < 1 || n > 80 || strings.ContainsAny(title, "\",\r\n\t") || !labels.HasVisible(title) {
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

// Validate dice si el título, la descripción y la fecha sirven, antes de escribir en ningún sitio.
func (in MilestoneInput) Validate() error {
	_, _, _, err := in.clean()
	return err
}

func isUnique(err error) bool { return store.IsUnique(err) }

func milestoneOf(m store.Milestone, open, closed int64) Milestone {
	out := Milestone{ID: m.ID, Title: m.Title, Description: m.Description, State: m.State, Open: int(open), Closed: int(closed)}
	if m.DueOn.Valid {
		t := m.DueOn.Time
		out.Due = &t
	}
	if m.State == "closed" && m.ClosedAt.Valid {
		t := m.ClosedAt.Time
		out.ClosedAt = &t
	}
	return out
}

// Milestones lista los hitos del proyecto con su progreso: primero los abiertos, por fecha.
func (s *Service) Milestones(ctx context.Context, p conv.Project) ([]Milestone, error) {
	rows, err := s.q.ListMilestones(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	scale, err := s.EstimateScale(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Milestone, 0, len(rows))
	for _, r := range rows {
		m := milestoneOf(store.Milestone{ID: r.ID, ProjectID: r.ProjectID, Title: r.Title, Description: r.Description, DueOn: r.DueOn, State: r.State, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ClosedAt: r.ClosedAt}, r.OpenCount, r.ClosedCount)
		if scale != "" {
			m.Estimates, m.PointsTotal, m.PointsDone, m.Unestimated = true, int(r.EstimateTotal), int(r.EstimateDone), int(r.UnestimatedOpen)
		}
		out = append(out, m)
	}
	return out, nil
}

// MilestoneNames son los hitos para elegir o filtrar: solo ID, título y estado, sin contar sus issues (Milestones los cuenta).
func (s *Service) MilestoneNames(ctx context.Context, p conv.Project) ([]Milestone, error) {
	rows, err := s.q.ListMilestoneNames(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Milestone, 0, len(rows))
	for _, r := range rows {
		out = append(out, Milestone{ID: r.ID, Title: r.Title, State: r.State})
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

type seenMilestoneKey struct{}

// WithSeenMilestone ata a UpdateMilestone el título y la descripción que tenía delante quien edita: si ya son otros, devuelve
// conv.ErrStale y no escribe nada.
func WithSeenMilestone(ctx context.Context, title, description string) context.Context {
	return context.WithValue(ctx, seenMilestoneKey{}, [2]string{title, description})
}

// UpdateMilestone edita título, descripción y fecha.
func (s *Service) UpdateMilestone(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, in MilestoneInput) error {
	title, desc, due, err := in.clean()
	if err != nil {
		return err
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if seen, ok := ctx.Value(seenMilestoneKey{}).([2]string); ok {
			// Con la fila bloqueada: otra edición no se cuela entre mirar y escribir. La fila antes que el cupo.
			if _, err := q.LockMilestoneOrder(ctx, store.LockMilestoneOrderParams{ProjectID: p.ID, ID: id}); err != nil {
				return err
			}
			now, err := q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id})
			if err != nil {
				return err
			}
			// Un formulario devuelve los saltos como CRLF, se hayan guardado como se hayan guardado.
			lf := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
			// Mandar lo que ya hay (un doble clic) no es un choque.
			changed := lf(seen[0]) != lf(now.Title) || lf(seen[1]) != lf(now.Description)
			if changed && (lf(title) != lf(now.Title) || lf(desc) != lf(now.Description)) {
				return conv.ErrStale
			}
		}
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
func (s *Service) SetMilestoneOpen(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, open bool) error {
	state := "closed"
	if open {
		state = "open"
	}
	m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id})
	if err != nil {
		return ErrMilestone
	}
	if err := s.q.SetMilestoneState(ctx, store.SetMilestoneStateParams{ProjectID: p.ID, ID: id, State: state}); err != nil {
		return err
	}
	if s.OnMilestone != nil && m.State != state {
		s.OnMilestone(ctx, p, actor, id, m.Title, open)
	}
	return nil
}

// DeleteMilestone borra un hito; sus issues quedan sin hito.
func (s *Service) DeleteMilestone(ctx context.Context, p conv.Project, by authz.Actor, id uuid.UUID) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		m, err := q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMilestone
		} else if err != nil {
			return err
		}
		// Lo de un agente queda en la papelera con su cupo contado: lo libera quien lo elimine para siempre.
		held := len(m.Title) + len(m.Description)
		if tx, open := db.TxFrom(ctx); open {
			if err := papelera.Keep(ctx, tx, by, papelera.What{Kind: papelera.Milestone, ID: id, Org: p.OrgID, Project: p.ID, Held: held}); err != nil {
				return err
			}
		}
		n, err := q.DeleteMilestone(ctx, store.DeleteMilestoneParams{ProjectID: p.ID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrMilestone
		}
		if !by.IsHuman() {
			return nil
		}
		return s.conv.ReleaseIn(ctx, q, p.ID, uuid.Nil, held)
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
