package deployments

// Bloquear un entorno: «no toquéis producción, estoy mirando algo». Mientras tanto no empieza ningún despliegue, salvo la
// vuelta atrás; saltar una espera no lo salta. Bloquea quien puede desplegar ahí, también un agente (parar es seguro).
// Desbloquea quien lo bloqueó, o una persona con su sesión web que pueda desplegar ahí o ajustar el proyecto.

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Lock bloquea el entorno diciendo por qué. Sobre uno ya bloqueado, da conflicto: no se pisa el motivo de otro.
func (s *Service) Lock(ctx context.Context, p store.Project, who Who, name, reason string) (Environment, error) {
	env, err := s.Environment(ctx, p, name)
	if err != nil {
		return Environment{}, err
	}
	if err := s.canDeploy(ctx, p, env, who); err != nil {
		return Environment{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Environment{}, atField(textos.EntregaAConTexto(invalid("%s", textos.EntregaAPorQueBloquea.En(idioma.ES)), textos.EntregaAPorQueBloquea), badReason)
	}
	if utf8.RuneCountInString(reason) > MaxText {
		return Environment{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaAMotivoMax.T(ctx, MaxText) }), badReason)
	}
	actor := who.Actor.ID
	n, err := s.q.LockEnvironment(ctx, store.LockEnvironmentParams{LockedByID: &actor, Reason: reason, ProjectID: p.ID, ID: env.ID})
	if err != nil {
		return Environment{}, err
	}
	if n == 0 {
		return Environment{}, conflictEntregaA(func(ctx context.Context) string { return textos.EntregaAYaBloqueado.T(ctx, env.Name) })
	}
	s.record(ctx, p, who, audit.EnvironmentLocked, env.ID, map[string]any{"name": env.Name, "motivo": reason})
	if s.OnLock != nil {
		s.OnLock(ctx, p, env.Name, true, reason, who)
	}
	return s.Environment(ctx, p, name)
}

// Unlock quita el bloqueo.
func (s *Service) Unlock(ctx context.Context, p store.Project, who Who, name string) (Environment, error) {
	env, err := s.Environment(ctx, p, name)
	if err != nil {
		return Environment{}, err
	}
	if !env.Locked() {
		return Environment{}, conflictEntregaA(func(ctx context.Context) string { return textos.EntregaANoBloqueado.T(ctx, env.Name) })
	}
	if !s.MayUnlock(ctx, p, who, env) {
		no := func(ctx context.Context) string { return textos.EntregaAQuienDesbloquea.T(ctx, env.Name) }
		return Environment{}, textos.EntregaAConFrase(forbidden(textos.EntregaAFrase(no).ES()), no)
	}
	if _, err := s.q.UnlockEnvironment(ctx, store.UnlockEnvironmentParams{ProjectID: p.ID, ID: env.ID}); err != nil {
		return Environment{}, err
	}
	s.record(ctx, p, who, audit.EnvironmentUnlocked, env.ID, map[string]any{"name": env.Name})
	if s.OnLock != nil {
		s.OnLock(ctx, p, env.Name, false, "", who)
	}
	return s.Environment(ctx, p, name)
}

// MayUnlock dice si who puede quitar el bloqueo de ese entorno.
func (s *Service) MayUnlock(ctx context.Context, p store.Project, who Who, env Environment) bool {
	if p.ArchivedAt.Valid || !s.CanView(ctx, who.Actor, p) {
		return false
	}
	// Quien lo puso, mientras siga pudiendo desplegar ahí.
	mine := env.lockedByID != uuid.Nil && env.lockedByID == who.Actor.ID
	if who.Actor.IsHuman() && who.Actor.Token == nil {
		return mine || s.canDeploy(ctx, p, env, who) == nil || s.CanConfigure(ctx, who.Actor, p)
	}
	return mine && s.canDeploy(ctx, p, env, who) == nil
}

// lockOf son los campos del bloqueo de una fila.
func lockOf(at pgtype.Timestamptz, by *uuid.UUID, reason string, env *Environment) {
	if !at.Valid {
		return
	}
	env.LockedAt, env.LockReason = at.Time, reason
	if by != nil {
		env.lockedByID = *by
	}
}
