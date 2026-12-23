package boards

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Access decide quién ve y quién cambia un tablero, siempre por authz.Can (docs/TABLEROS.md):
//
//   - Leer: depende de la visibilidad del tablero. public lo lee cualquiera (incluso sin cuenta), internal pide `org.read`
//     (cualquier miembro de la organización) y private pide `org.project.create` (mantenedores y dueños) o ser quien lo creó.
//   - Cambiar (ítems, valores, campos, vistas, reglas, ajustes del tablero): `org.project.create`, que es lo que ya pide la
//     organización para crear proyectos. No hay una acción nueva: un token que lo lleve en su alcance también puede.
//   - Ver un ítem: además `project.read` del proyecto del issue. La visibilidad del tablero nunca amplía lo que se ve de un issue.
type Access struct {
	Authz *authz.Authorizer
}

// CanRead dice si el actor puede ver el tablero.
func (a Access) CanRead(ctx context.Context, actor authz.Actor, b Board) bool {
	if actor.Disabled {
		return false
	}
	switch b.Visibility {
	case authz.VisPublic:
		// Público no quiere decir fuera de la organización: a quien ella deja fuera tampoco se lo enseña con su cuenta.
		return a.Authz.SeesPublic(ctx, actor, b.OrgID)
	case authz.VisInternal:
		return a.Authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(b.OrgID))
	}
	if a.Authz.Can(authz.ForBoards(ctx), actor, authz.OrgProjectCreate, authz.OrgRes(b.OrgID)) {
		return true
	}
	return b.CreatedBy != nil && *b.CreatedBy == actor.ID && a.Authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(b.OrgID))
}

// CanEdit dice si el actor puede cambiar el tablero.
func (a Access) CanEdit(ctx context.Context, actor authz.Actor, orgID uuid.UUID) bool {
	return a.Authz.Can(authz.ForBoards(ctx), actor, authz.OrgProjectCreate, authz.OrgRes(orgID))
}

// CanKeepViews dice si el actor guarda vistas suyas en el tablero: una persona o un agente que lo puede leer y al que la organización
// trata como quien es (fuera de sus redes cuenta como nadie: lee lo público y no guarda nada). Sin esto no las ve.
func (a Access) CanKeepViews(ctx context.Context, actor authz.Actor, b Board) bool {
	return a.CanRead(ctx, actor, b) && a.Authz.KeepsViews(ctx, actor, b.OrgID)
}

// Readable arma la función que dice qué proyectos puede leer el actor (los ítems de los demás no salen).
func (a Access) Readable(ctx context.Context, actor authz.Actor) func(uuid.UUID) bool {
	ps, err := a.Authz.VisibleProjects(ctx, actor)
	set := make(map[uuid.UUID]bool, len(ps))
	for _, p := range ps {
		set[p.ID] = true
	}
	return func(id uuid.UUID) bool { return err == nil && set[id] }
}
