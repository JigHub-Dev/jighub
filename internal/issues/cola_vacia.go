package issues

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Aviso de que la cola de un proyecto quedó sin tareas (docs/diseno/COLA-DE-AGENTES.md, «Cuando la cola se vacía»): quien deja
// un enjambre trabajando se entera de que terminó. Una vez por vaciado, y sin nada escrito por nadie: solo cuántas.

const (
	// queueDrainSettle es cuánto tiene que seguir vacía antes de avisar: entre una tarea y la siguiente que se pone no hay final.
	queueDrainSettle = 5 * time.Minute
	// queueDrainQuiet: si se volvió a llenar y vaciar antes de esto desde el último aviso, es la misma tanda y no se repite.
	queueDrainQuiet = 30 * time.Minute

	queueDrainedSubject = "cola-sin-tareas"
)

// QueueDrain es una cola que quedó sin tareas que repartir ni tomadas.
type QueueDrain struct {
	Done      int       // terminadas desde el vaciado anterior
	Exhausted int       // siguen en la cola con los intentos agotados
	Since     time.Time // desde cuándo está vacía: distingue un vaciado de otro
}

// sweepDrained avisa de las colas que se vaciaron; va en la pasada de fondo (SweepQueue). Si algo no se puede leer o guardar,
// el proyecto se queda por avisar y la pasada siguiente lo reintenta.
func (s *Service) sweepDrained(ctx context.Context) error {
	now := s.Now()
	if err := s.q.QueueDrainArm(ctx, QueueMaxTries); err != nil {
		return fmt.Errorf("cola: anotar las que tienen tareas: %w", err)
	}
	if err := s.q.QueueDrainEmpty(ctx, store.QueueDrainEmptyParams{Now: queueTime(now), MaxTries: QueueMaxTries}); err != nil {
		return fmt.Errorf("cola: anotar las vacías: %w", err)
	}
	rows, err := s.q.QueueDrainDue(ctx, store.QueueDrainDueParams{Before: queueTime(now.Add(-queueDrainSettle)), MaxRows: queueSweepProjects})
	if err != nil {
		return fmt.Errorf("cola: proyectos vaciados: %w", err)
	}
	var failed []error
	for _, r := range rows {
		p := conv.Project{ID: r.ID, OrgID: r.OrgID, OrgSlug: r.OrgSlug, Slug: r.Slug}
		var told pgtype.Timestamptz
		repeated := r.ToldAt.Valid && r.EmptySince.Time.Sub(r.ToldAt.Time) < queueDrainQuiet
		if !r.Archived && !repeated {
			sent, err := s.tellDrained(ctx, p, r.CountedFrom.Time, r.EmptySince.Time)
			if err != nil {
				failed = append(failed, fmt.Errorf("cola de %s/%s: %w", p.OrgSlug, p.Slug, err))
				continue
			}
			if sent {
				told = queueTime(now)
			}
		}
		if err := s.q.QueueDrainDisarm(ctx, store.QueueDrainDisarmParams{ProjectID: p.ID, EmptySince: r.EmptySince, Told: told}); err != nil {
			failed = append(failed, fmt.Errorf("cola de %s/%s: %w", p.OrgSlug, p.Slug, err))
		}
	}
	return errors.Join(failed...)
}

// tellDrained avisa de un vaciado, salvo que desde el anterior no terminara ni se agotara nada (se sacaron a mano): entonces
// devuelve false.
func (s *Service) tellDrained(ctx context.Context, p conv.Project, from, since time.Time) (bool, error) {
	c, err := s.q.QueueDrainCounts(ctx, store.QueueDrainCountsParams{ProjectID: p.ID, Since: queueTime(from), MaxTries: QueueMaxTries})
	if err != nil {
		return false, err
	}
	if c.Done == 0 && c.NewlyExhausted == 0 {
		return false, nil
	}
	d := QueueDrain{Done: int(c.Done), Exhausted: int(c.Exhausted), Since: since}
	if err := s.drainedNotice(ctx, p, from, d); err != nil {
		return false, err
	}
	if s.OnDrained != nil {
		if err := s.OnDrained(ctx, p, d); err != nil {
			return false, err
		}
	}
	return true, nil
}

// drainedNotice lo deja en la bandeja (y de ahí al teléfono y a los resúmenes) de quien recibe los avisos de la cola: quien
// mantiene y quien puso las tareas.
func (s *Service) drainedNotice(ctx context.Context, p conv.Project, from time.Time, d QueueDrain) error {
	var people []uuid.UUID
	if s.Maintainers != nil {
		var err error
		if people, err = s.Maintainers(ctx, p.ID); err != nil {
			return err
		}
	}
	added, err := s.q.QueueDrainAdders(ctx, store.QueueDrainAddersParams{ProjectID: p.ID, Since: queueTime(from)})
	if err != nil {
		return err
	}
	people = append(people, added...)
	full := p.OrgSlug + "/" + p.Slug
	title := fmt.Sprintf("%s: la cola de agentes quedó sin tareas. Terminadas: %d. Agotadas: %d.", full, d.Done, d.Exhausted)
	href, raw := "/"+full+"/issues/cola", []byte("{}")
	seen := map[uuid.UUID]bool{}
	for _, u := range people {
		if seen[u] {
			continue
		}
		seen[u] = true
		if s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: u, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			continue
		}
		pid := p.ID
		_, err = s.q.QueueNoticeBump(ctx, store.QueueNoticeBumpParams{UserID: u, ProjectID: pid, Subject: queueDrainedSubject, Title: title, Href: href, Detail: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQueue),
				Urgency: string(notify.Summary), Subject: queueDrainedSubject, Title: title, Href: href, Detail: raw})
		}
		if err != nil {
			return err
		}
	}
	return nil
}
