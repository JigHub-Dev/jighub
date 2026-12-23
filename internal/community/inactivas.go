package community

// Discusiones sin actividad. Apagado por omisión. Con los plazos puestos, a los Days días sin actividad se avisa en la propia
// discusión y en la bandeja de quien la abrió (nunca por correo); si pasan CloseDays más sin que nadie escriba, se cierra como
// desactualizada. Quien la abrió la reabre con «Reabrir». Se repasa al abrir la lista
// (SweepInactive) y con el trabajo del reloj de los recordatorios (SweepAllInactive), para el proyecto que nadie abre. No toca las fijadas, las bloqueadas, las ocultas, los anuncios ni las convertidas en issue.

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Los topes de los plazos. DefaultInactiveCloseDays es el margen tras el aviso cuando no se dice otro.
const (
	MinInactiveDays          = 7
	MaxInactiveDays          = 365
	DefaultInactiveCloseDays = 14

	inactiveBatch = 50 // discusiones por repaso
	inactiveEvery = 10 * time.Minute
)

// Las entradas de la línea de tiempo.
const (
	EventInactiveWarned = "discussion_stale"
	EventInactiveClosed = "discussion_stale_closed"
)

// Inactivity son los plazos de un proyecto. Days 0: apagado.
type Inactivity struct {
	Days      int
	CloseDays int
}

var (
	inactiveSweeps  sync.Map // uuid del proyecto -> time.Time del último repaso
	inactivityActor = conv.Actor{Kind: "system", Name: "jighub"}
)

// Inactivity lee los plazos del proyecto.
func (s *Service) Inactivity(ctx context.Context, projectID uuid.UUID) (Inactivity, error) {
	var st Inactivity
	err := s.pool.QueryRow(ctx, `SELECT days, close_days FROM discussion_stale_settings WHERE project_id = $1`, projectID).Scan(&st.Days, &st.CloseDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return Inactivity{CloseDays: DefaultInactiveCloseDays}, nil
	}
	return st, err
}

// SaveInactivity guarda los plazos; Days 0 lo apaga. Quien llama ya comprobó que es una persona que mantiene el proyecto.
// Devuelve lo guardado.
func (s *Service) SaveInactivity(ctx context.Context, projectID uuid.UUID, st Inactivity) (Inactivity, error) {
	if st.Days == 0 {
		_, err := s.pool.Exec(ctx, `DELETE FROM discussion_stale_settings WHERE project_id = $1`, projectID)
		return Inactivity{CloseDays: DefaultInactiveCloseDays}, err
	}
	if st.CloseDays == 0 {
		st.CloseDays = DefaultInactiveCloseDays
	}
	if st.Days < MinInactiveDays || st.Days > MaxInactiveDays {
		return st, campoerr.Con(userError("el aviso por falta de actividad va de 7 a 365 días (0 lo apaga)"), campoerr.Dato{Field: "days", Min: MinInactiveDays, Max: MaxInactiveDays})
	}
	if st.CloseDays < 1 || st.CloseDays > MaxInactiveDays {
		return st, campoerr.Con(userError("el cierre tras el aviso va de 1 a 365 días"), campoerr.Dato{Field: "close_days", Min: 1, Max: MaxInactiveDays})
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO discussion_stale_settings (project_id, days, close_days) VALUES ($1, $2, $3)
ON CONFLICT (project_id) DO UPDATE SET days = $2, close_days = $3, updated_at = now()
WHERE (discussion_stale_settings.days, discussion_stale_settings.close_days) IS DISTINCT FROM ($2, $3)`, projectID, st.Days, st.CloseDays)
	return st, err
}

type inactiveDiscussion struct {
	number int32
	title  string
	author *uuid.UUID
	last   time.Time
	warned *time.Time
}

// CloseInactive avisa y cierra las discusiones sin actividad de p. Devuelve cuántas avisó y cuántas cerró.
func (s *Service) CloseInactive(ctx context.Context, p store.Project, cv *conv.Service, cp conv.Project) (warned, closed int, err error) {
	if cv == nil || !p.DiscussionsOn || p.DiscussionsReadOnly || p.ArchivedAt.Valid {
		return 0, 0, nil
	}
	ctx = authz.AsSystem(ctx) // cerrar por inactividad es regla del proyecto, no lo pide quien abre la lista
	rows, err := s.pool.Query(ctx, `SELECT d.number, d.title, d.author_id, d.last_activity_at, w.at
FROM discussion_stale_settings s
JOIN discussions d ON d.project_id = s.project_id
JOIN discussion_categories c ON c.id = d.category_id
LEFT JOIN LATERAL (SELECT max(e.created_at) AS at FROM conv_events e
    WHERE e.project_id = d.project_id AND e.subject_kind = 'discussion' AND e.subject_key = d.number::text
      AND e.kind = $2 AND e.created_at >= GREATEST(d.last_activity_at, s.updated_at)) w ON true
WHERE s.project_id = $1 AND d.state = 'abierta' AND NOT d.hidden AND NOT d.locked AND NOT d.pinned AND d.converted_issue IS NULL
  AND c.kind <> $3 AND d.last_activity_at <= now() - make_interval(days => s.days)
  AND (w.at IS NULL OR w.at <= now() - make_interval(days => s.close_days))
ORDER BY d.last_activity_at LIMIT $4`, p.ID, EventInactiveWarned, CatAnnouncement, inactiveBatch)
	if err != nil {
		return 0, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (d inactiveDiscussion, err error) {
		return d, r.Scan(&d.number, &d.title, &d.author, &d.last, &d.warned)
	})
	if err != nil || len(list) == 0 {
		return 0, 0, err
	}
	st, err := s.Inactivity(ctx, p.ID)
	if err != nil {
		return 0, 0, err
	}
	for _, d := range list {
		sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.number))}
		if d.warned == nil {
			data := map[string]any{"idle_days": int(time.Since(d.last).Hours() / 24), "close_in_days": st.CloseDays}
			if err := cv.RecordEvent(ctx, sub, inactivityActor, EventInactiveWarned, data); err != nil {
				return warned, closed, err
			}
			warned++
			if d.author != nil {
				_ = cv.Notify(ctx, sub, d.author, "", "stale", inactivityActor, d.title)
			}
			continue
		}
		// closed_by es quien la abrió: así puede reabrirla (D36). Si alguien escribió o la tocó mientras tanto, no se cierra.
		tag, err := s.pool.Exec(ctx, `UPDATE discussions SET state = 'cerrada', closed_by = author_id, close_reason = $4, duplicate_of = NULL, last_activity_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'abierta' AND NOT locked AND NOT pinned AND NOT hidden AND last_activity_at = $3`,
			p.ID, d.number, d.last, CloseOutdated)
		if err != nil {
			return warned, closed, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		closed++
		if err := cv.RecordEvent(ctx, sub, inactivityActor, EventInactiveClosed, nil); err != nil {
			return warned, closed, err
		}
	}
	return warned, closed, nil
}

// SweepInactive es CloseInactive para cuando se abre la lista: cada proyecto como mucho cada diez minutos, y un fallo no rompe
// la página.
func (s *Service) SweepInactive(ctx context.Context, p store.Project, cv *conv.Service, cp conv.Project) {
	now := time.Now()
	if last, ok := inactiveSweeps.Load(p.ID); ok && now.Sub(last.(time.Time)) < inactiveEvery {
		return
	}
	inactiveSweeps.Store(p.ID, now)
	if _, _, err := s.CloseInactive(ctx, p, cv, cp); err != nil {
		slog.WarnContext(ctx, "discusiones sin actividad: no se pudo repasar", "proyecto", p.ID, "error", err)
	}
}

// SweepAllInactive repasa los proyectos que encendieron el cierre, aunque nadie abra su lista (jobs.ReviewReminder). Cada uno
// se mira con su organización; el orden es al azar para que, si no da tiempo a todos, no queden siempre los mismos.
func (s *Service) SweepAllInactive(ctx context.Context, cv *conv.Service) error {
	rows, err := s.pool.Query(ctx, `SELECT p.id FROM discussion_stale_settings s JOIN projects p ON p.id = s.project_id
WHERE p.discussions_on AND NOT p.discussions_read_only AND p.archived_at IS NULL AND p.quarantined_at IS NULL AND p.restore_closed_at IS NULL
  AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
ORDER BY random()`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		// Con el plazo del trabajo casi agotado no se empieza otro: quedaría a medias.
		if d, ok := ctx.Deadline(); ctx.Err() != nil || (ok && time.Until(d) < 20*time.Second) {
			break
		}
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil {
			slog.WarnContext(ctx, "discusiones sin actividad: no se pudo leer el proyecto", "proyecto", id, "error", err)
			continue
		}
		own := rls.WithOrg(ctx, p.OrgID)
		org, err := s.q.GetOrg(own, p.OrgID)
		if err != nil {
			slog.WarnContext(ctx, "discusiones sin actividad: no se pudo leer la organización", "proyecto", id, "error", err)
			continue
		}
		s.SweepInactive(own, p, cv, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug})
	}
	return nil
}
