package deployments

// Vuelta atrás automática, en los entornos que la tienen puesta (apagada de entrada). jighub no ejecuta nada: apunta el pedido
// de vuelta atrás y el guion de quien despliega lo aplica. Hay dos motivos:
//   - el despliegue acaba fallido (lo dice el guion, o se pasa del límite): se vuelve a poner lo último que acabó bien;
//   - fallan sus checks: el verificador revierte un cambio que lleva lo puesto: se vuelve al @N correcto que no lo lleva.
// El entorno conserva su visto bueno. Un entorno bloqueado no se toca: el bloqueo es de una persona que está en ello. Una
// vuelta atrás que falla no encadena otra, y el pedido automático no cancela lo que otros tenían esperando.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxBrokenBack es cuántos @N con cambios revertidos se saltan buscando a cuál volver.
const maxBrokenBack = 20

// rollbackFailed pide la vuelta atrás tras un despliegue fallido. No devuelve error: el fallo ya quedó apuntado.
func (s *Service) rollbackFailed(ctx context.Context, p store.Project, env Environment, failed Deployment) {
	if !env.AutoRollback || env.Removed || env.Locked() || failed.Rollback || p.ArchivedAt.Valid {
		return
	}
	ctx = context.WithoutCancel(ctx)
	err := func() error {
		current, err := s.current(ctx, p)
		if err != nil {
			return err
		}
		good, ok := current[env.ID]
		if !ok || uint64(good.Tx) == failed.Tx { // nada bueno a lo que volver, o se repetía lo mismo
			return nil
		}
		if busy, err := s.deploying(ctx, p, env); err != nil || busy {
			return err
		}
		return s.requestRollback(ctx, p, env, uint64(good.Tx),
			fmt.Sprintf("Vuelta atrás automática: falló el despliegue de @%d; se vuelve a poner @%d, lo último que acabó bien.", failed.Tx, good.Tx)) // idioma: no (nota guardada y registro)
	}()
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo pedir la vuelta atrás automática", "entorno", env.Name, "despliegue", failed.ID, "error", err)
	}
}

// deploying dice si hay algo en curso en el entorno: alguien ya lo está cambiando.
func (s *Service) deploying(ctx context.Context, p store.Project, env Environment) (bool, error) {
	open, err := s.q.ListOpenDeployments(ctx, p.ID)
	if err != nil {
		return false, err
	}
	for _, d := range open {
		if d.EnvironmentID == env.ID && d.State == StateRunning {
			return true, nil
		}
	}
	return false, nil
}

// AutoRollbacks mira lo puesto en los entornos con vuelta atrás automática: si el verificador revirtió un cambio que lleva,
// pide volver.
func (s *Service) AutoRollbacks(ctx context.Context) error {
	all := rls.Maintenance(ctx, "volver atrás solos los entornos con un cambio que no pasó la verificación, de cualquier organización") // idioma: no (nota guardada y registro)
	rows, err := s.q.ListAutoRollbackEnvironments(all)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := s.autoRollback(all, r); err != nil {
			failed = append(failed, fmt.Errorf("entorno %s: %w", r.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) autoRollback(ctx context.Context, r store.Environment) error {
	p, err := s.q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	env, err := s.Environment(ctx, p, r.Name)
	if err != nil || env.Locked() {
		return err
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	cur, ok := current[env.ID]
	if !ok {
		return nil
	}
	change, revert, err := s.Broken(ctx, p, uint64(cur.Tx))
	if err != nil || change == 0 {
		return err
	}
	// Una vez por cada cosa puesta: cancelada o rechazada, no vuelve. Y con algo abierto, ya se está en ello.
	n, err := s.q.CountRollbacksSince(ctx, store.CountRollbacksSinceParams{ProjectID: p.ID, EnvironmentID: env.ID,
		Since: pgtype.Timestamptz{Time: cur.FinishedAt.Time, Valid: true}})
	if err != nil || n > 0 {
		return err
	}
	open, err := s.q.ListOpenDeployments(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, d := range open {
		if d.EnvironmentID == env.ID {
			return nil
		}
	}
	below := change
	for range maxBrokenBack {
		prev, err := s.q.PreviousGoodDeployment(ctx, store.PreviousGoodDeploymentParams{ProjectID: p.ID, EnvironmentID: env.ID, Below: int64(below)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		also, _, err := s.Broken(ctx, p, uint64(prev.Tx))
		if err != nil {
			return err
		}
		if also == 0 {
			return s.requestRollback(ctx, p, env, uint64(prev.Tx),
				fmt.Sprintf("Vuelta atrás automática: @%d lleva @%d, que el verificador revirtió en @%d; se vuelve a @%d.", cur.Tx, change, revert, prev.Tx)) // idioma: no (nota guardada y registro)
		}
		below = also
	}
	return nil
}

// requestRollback apunta el pedido, firmado por jighub, y lo anota en la auditoría.
func (s *Service) requestRollback(ctx context.Context, p store.Project, env Environment, tx uint64, note string) error {
	d, err := s.request(ctx, p, env, system, Request{Environment: env.Name, Tx: tx, Note: note, Rollback: true, byEnvironment: true})
	var e *Error
	if errors.As(err, &e) { // ya hay uno igual abierto, o el tope del día
		slog.InfoContext(ctx, "despliegues: la vuelta atrás automática no se apuntó", "entorno", env.Name, "tx", tx, "motivo", e.Msg)
		return nil
	} else if err != nil {
		return err
	}
	s.record(ctx, p, system, audit.DeploymentRequested, d.ID, map[string]any{"environment": env.Name, "tx": tx, "automatic_rollback": true, "reason": note})
	return nil
}
