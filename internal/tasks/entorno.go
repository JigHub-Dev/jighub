package tasks

// Lo que las reglas de un entorno frenan también a una tarea que lo declara (`environment`): su bloqueo y quién puede desplegar
// ahí. Sin eso, con «producción» bloqueada la automática seguiría desplegando encima, y donde solo despliegan las personas
// elegidas un agente desplegaría lanzando una tarea. Las demás reglas (visto bueno, esperas, ventanas) son de los despliegues
// apuntados en Entornos. Un entorno que el proyecto no tiene en Entornos no tiene reglas.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func (s *Runs) environmentOf(ctx context.Context, p store.Project, name string) (store.Environment, bool, error) {
	env, err := s.q.GetEnvironment(ctx, store.GetEnvironmentParams{ProjectID: p.ID, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Environment{}, false, nil
	}
	return env, err == nil, err
}

// locked dice por qué tx no puede empezar en el entorno por estar bloqueado; vacío: puede. La vuelta atrás (tx anterior a lo
// puesto) entra; que además la haya autorizado una persona lo mira retreating.
func (s *Runs) locked(ctx context.Context, p store.Project, name string, tx uint64) (string, error) {
	return dichoEntregaB(s.lockedEntregaB(ctx, p, name, tx))
}

// dichoEntregaB es la frase en español, que es lo que se guarda y recibe la API.
func dichoEntregaB(f textos.EntregaAFrase, err error) (string, error) {
	if f == nil {
		return "", err
	}
	return f.ES(), err
}

// lockedEntregaB es locked en los dos idiomas; nil: puede.
func (s *Runs) lockedEntregaB(ctx context.Context, p store.Project, name string, tx uint64) (textos.EntregaAFrase, error) {
	if name == "" {
		return nil, nil
	}
	env, ok, err := s.environmentOf(ctx, p, name)
	if err != nil || !ok || !env.LockedAt.Valid {
		return nil, err
	}
	floor, err := s.floor(ctx, p, name)
	if err != nil || tx < floor {
		return nil, err
	}
	return func(ctx context.Context) string { return textos.EntregaBEntornoBloqueado.T(ctx, name, env.LockReason) }, nil
}

// barred dice por qué actor no despliega en el entorno; vacío: puede. Es lo que se mira al apuntar un despliegue: el límite de
// entornos de su token y, donde solo despliegan las personas elegidas, si es una de ellas.
func (s *Runs) barred(ctx context.Context, p store.Project, name string, actor authz.Actor) (string, error) {
	return dichoEntregaB(s.barredEntregaB(ctx, p, name, actor))
}

// barredEntregaB es barred en los dos idiomas; nil: puede.
func (s *Runs) barredEntregaB(ctx context.Context, p store.Project, name string, actor authz.Actor) (textos.EntregaAFrase, error) {
	if name == "" {
		return nil, nil
	}
	if !actor.Token.ReachesEnvironment(name) {
		return func(ctx context.Context) string { return textos.EntregaBTokenNoEn.T(ctx, name) }, nil
	}
	env, ok, err := s.environmentOf(ctx, p, name)
	if err != nil || !ok || !env.PeopleOnly {
		return nil, err
	}
	if actor.IsHuman() {
		chosen, err := s.q.IsDeployer(ctx, store.IsDeployerParams{ProjectID: p.ID, EnvironmentID: env.ID, UserID: actor.ID})
		if err != nil || chosen {
			return nil, err
		}
		for _, team := range env.DeployerTeamIds {
			in, err := s.q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: team, UserID: actor.ID})
			if err != nil || in {
				return nil, err
			}
		}
	}
	return func(ctx context.Context) string { return textos.EntregaBSoloElegidas.T(ctx, name) }, nil
}
