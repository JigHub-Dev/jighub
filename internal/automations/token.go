package automations

// Una regla creada o encendida con un token queda limitada a él: se guarda lo que el token alcanzaba y en cada pasada vale lo
// más estrecho entre eso, lo que el token alcanza hoy y lo que la cuenta puede hoy. Token revocado o vencido: la regla se apaga.

import (
	"context"
	"errors"

	"jighub/internal/authz"
	"jighub/internal/diferido"
	"jighub/internal/store"
)

// tokenLimit es el alcance guardado con la regla (internal/diferido). Kind vacío: se creó o se encendió con una sesión.
type tokenLimit = diferido.Limit

// limitOf es lo que se guarda al crear o encender una regla. Sin token solo vale la sesión de una persona: es lo único que deja
// una regla sin límite. Un token que no es personal ni de una aplicación no sirve.
func (s *Service) limitOf(ctx context.Context, actor authz.Actor) (tokenLimit, error) {
	if actor.Token == nil && !actor.IsHuman() {
		return tokenLimit{}, ErrForbidden
	}
	l, err := diferido.Of(ctx, s.pool, actor.ID, actor.Token)
	if errors.Is(err, diferido.ErrNoLimit) {
		return tokenLimit{}, ErrForbidden
	}
	return l, err
}

// limited devuelve con qué se comprueba una regla que vino de un token; false si el token ya no vale (diferido.Actors).
func (s *Service) limited(ctx context.Context, owner authz.Actor, l tokenLimit) ([]authz.Actor, bool, error) {
	return diferido.Actors(ctx, s.pool, s.now(), owner, l)
}

// canDo pide lo que haría falta para hacer a mano lo que hace la regla. Mandar en las reglas (project.settings) no basta: un
// token que no puede asignar o editar tableros tampoco puede pedir a una regla que lo haga.
func (s *Service) canDo(ctx context.Context, actor authz.Actor, p store.Project, action string) error {
	type need struct {
		act authz.Action
		res authz.Resource
	}
	needs := []need{{authz.ProjectRead, authz.ProjectRes(p)}} // también para la vista previa, que enseña títulos
	switch action {
	case ActionQueue: // meter trabajo en la cola lo manda una persona, como a mano
		if !actor.IsHuman() {
			return ErrPersonQueue
		}
		needs = append(needs, need{authz.ProjectLand, authz.ProjectRes(p)})
	case ActionAssign, ActionLabel, ActionDue, ActionUnassign:
		needs = append(needs, need{authz.ProjectLand, authz.ProjectRes(p)}) // asignar y etiquetar es ordenar el trabajo, como en la API
	case ActionMove, ActionArchive:
		needs = append(needs, need{authz.OrgProjectCreate, authz.OrgRes(p.OrgID)}) // editar tableros (boards.Access)
	}
	for _, n := range needs {
		// Aquí org.project.create solo se pide para editar tableros, no para crear proyectos.
		d, err := s.authz.Decide(authz.ForBoards(ctx), actor, n.act, n.res)
		if err != nil {
			return err
		}
		if !d.Allowed {
			return ErrForbidden
		}
	}
	return nil
}
