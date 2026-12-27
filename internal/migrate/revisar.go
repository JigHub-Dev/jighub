package migrate

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// recheck mira que quien pidió la migración siga pudiendo hacer lo que pidió: cambiar el proyecto de destino o, si es nuevo, crear
// proyectos en la organización (authz.Recheck).
func (s *Service) recheck(ctx context.Context, m store.Migration) error {
	if m.Target == TargetExisting && m.ProjectID != nil {
		p, err := s.Q.GetProjectByID(ctx, *m.ProjectID)
		if err != nil {
			return err
		}
		return s.Authz.Recheck(ctx, m.RequestedBy, authz.ProjectSettings, authz.ProjectRes(p))
	}
	return s.Authz.Recheck(ctx, m.RequestedBy, authz.OrgProjectCreate, authz.OrgRes(m.OrgID))
}

// revoked cierra la migración porque quien la pidió ya no puede. Lo traído se queda.
func (s *Service) revoked(ctx context.Context, m store.Migration, why error) {
	msg := why.Error() + " Lo traído hasta aquí se queda en el proyecto." // idioma: no (se guarda en la migración)
	s.finish(context.WithoutCancel(ctx), m, StFailed, msg, "permiso", msg)
}

// staleAfter es cuánto puede llevar sin moverse una migración «en marcha» antes de darla por abandonada (su trabajo dura 6 h).
const staleAfter = 12 * time.Hour

var oneAtATime = textos.EntregaCUnaALaVez

func errOneAtATime() error {
	return textos.EntregaFFijo(conflict("%s", oneAtATime.En(idioma.ES)), oneAtATime)
}

// Claim aparta el turno de una persona que no tiene ninguna migración viva, para arrancar algo suyo; release se llama siempre que
// no haya error.
func (s *Service) Claim(ctx context.Context, user uuid.UUID) (release func(), err error) {
	if _, busy := s.starting.LoadOrStore(user, true); busy {
		return nil, errOneAtATime()
	}
	release = func() { s.starting.Delete(user) }
	busy, err := s.Busy(ctx, user)
	if err == nil && busy {
		err = errOneAtATime()
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// claim es Claim para una migración: cada persona lleva una a la vez, contando las importaciones de issues.
func (s *Service) claim(ctx context.Context, user uuid.UUID) (release func(), err error) {
	release, err = s.Claim(ctx, user)
	if err != nil {
		return nil, err
	}
	if s.IssueMgr != nil && s.IssueMgr.Busy(user) {
		release()
		return nil, errOneAtATime()
	}
	return release, nil
}

// Busy dice si esa persona tiene una migración viva, en la organización que sea.
func (s *Service) Busy(ctx context.Context, user uuid.UUID) (bool, error) {
	ctx = rls.Maintenance(ctx, "una migración por persona, en cualquier organización") // idioma: no (rls)
	return s.Q.HasLiveMigration(ctx, store.HasLiveMigrationParams{RequestedBy: &user, Since: pgtype.Timestamptz{Time: s.now().Add(-staleAfter), Valid: true}})
}

// abandoned dice si está «en marcha» pero ya no la mueve ningún trabajo.
func (s *Service) abandoned(m store.Migration) bool {
	return m.State == StRunning && s.now().Sub(m.UpdatedAt.Time) > staleAfter
}

type queuedKey struct{}

type attemptKey struct{}

// plainAttempts es cuántos intentos tiene un fallo que no es del origen.
const plainAttempts = 4

// WithAttempt dice qué intento de la cola es este.
func WithAttempt(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, attemptKey{}, n)
}

func attempt(ctx context.Context) int {
	n, _ := ctx.Value(attemptKey{}).(int)
	return n
}

// WithQueuedAt dice desde cuándo está en la cola este trabajo: el plazo total cuenta desde ahí, no desde la primera vez que se pidió.
func WithQueuedAt(ctx context.Context, t time.Time) context.Context {
	return context.WithValue(ctx, queuedKey{}, t)
}

func since(ctx context.Context, m store.Migration) time.Time {
	if t, ok := ctx.Value(queuedKey{}).(time.Time); ok && t.After(m.CreatedAt.Time) {
		return t
	}
	return m.CreatedAt.Time
}
