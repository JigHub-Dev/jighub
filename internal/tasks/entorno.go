package tasks

// Lo que las reglas de un entorno frenan también a una tarea que lo declara (`environment`): su bloqueo y quién puede desplegar
// ahí. Sin eso, con «producción» bloqueada la automática seguiría desplegando encima, y donde solo despliegan las personas
// elegidas un agente desplegaría lanzando una tarea. Las demás reglas (visto bueno, esperas, ventanas) son de los despliegues
// apuntados en Entornos. Un entorno que el proyecto no tiene en Entornos no tiene reglas.

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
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
	if name == "" {
		return "", nil
	}
	env, ok, err := s.environmentOf(ctx, p, name)
	if err != nil || !ok || !env.LockedAt.Valid {
		return "", err
	}
	floor, err := s.floor(ctx, p, name)
	if err != nil || tx < floor {
		return "", err
	}
	return fmt.Sprintf("El entorno %s está bloqueado: %s. Mientras lo esté solo entra la vuelta atrás; lo quita quien lo puso, o una persona en Entornos.", name, env.LockReason), nil
}

// barred dice por qué actor no despliega en el entorno; vacío: puede. Es lo que se mira al apuntar un despliegue: el límite de
// entornos de su token y, donde solo despliegan las personas elegidas, si es una de ellas.
func (s *Runs) barred(ctx context.Context, p store.Project, name string, actor authz.Actor) (string, error) {
	if name == "" {
		return "", nil
	}
	if !actor.Token.ReachesEnvironment(name) {
		return "Este token no despliega en " + name + ".", nil
	}
	env, ok, err := s.environmentOf(ctx, p, name)
	if err != nil || !ok || !env.PeopleOnly {
		return "", err
	}
	if actor.IsHuman() {
		chosen, err := s.q.IsDeployer(ctx, store.IsDeployerParams{ProjectID: p.ID, EnvironmentID: env.ID, UserID: actor.ID})
		if err != nil || chosen {
			return "", err
		}
		for _, team := range env.DeployerTeamIds {
			in, err := s.q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: team, UserID: actor.ID})
			if err != nil || in {
				return "", err
			}
		}
	}
	return "En " + name + " solo despliegan las personas elegidas.", nil
}
