package authz

// Decidir sobre una organización o un proyecto pregunta a la base, una detrás de otra, por cada regla. Aquí se preguntan todas
// en una ida antes de empezar: son las mismas consultas, con los mismos argumentos y el mismo contexto, así que quien decide
// después las encuentra recordadas y las reglas no cambian. No decide nada: si algo falla, lo vuelve a preguntar quien decide.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// recordando son las consultas que recuerdan la respuesta (package recuerdo). Con otras, leer por adelantado sería leer dos veces.
type recordando interface{ Recuerda() }

// seeingOrg corre read viendo las filas de org, se esté atendiendo a esa organización o a otra.
func seeingOrg(ctx context.Context, org uuid.UUID, why string, read func(context.Context) error) error {
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		return read(ctx)
	}
	return db.Seeing(ctx, org, why, read)
}

func (a *Authorizer) juntar(ctx context.Context, actor Actor, res Resource) {
	org := res.OrgID
	if actor.IsAnonymous() || org == uuid.Nil || (res.Kind != KindProject && res.Kind != KindOrg) || !db.Remembering(ctx) {
		return
	}
	if _, ok := a.q.(recordando); !ok {
		return
	}
	if actor.Token == nil { // una sesión de otra organización cuenta como nadie: de esta no se le lee nada
		if actor = seenFrom(ctx, actor, org); actor.IsAnonymous() {
			return
		}
	}
	key := struct{ Org, Actor, Token uuid.UUID }{Org: org, Actor: actor.ID}
	if actor.Token != nil {
		key.Token = actor.Token.ID
	}
	// Una vez por petición y organización (y otra si entre tanto se escribió, que es cuando se olvida lo leído). No por
	// proyecto: quien recorre muchos no pagaría la ida de más en cada uno.
	_, _ = db.Once(ctx, "authz.juntar", key, func() (bool, error) {
		return true, db.Juntas(ctx, a.lecturas(actor, res)...)
	})
}

// lecturas son lo que shut, fromNetwork, credential y los roles preguntan de actor. Sus errores no cuentan aquí.
func (a *Authorizer) lecturas(actor Actor, res Resource) []func(context.Context) error {
	org := res.OrgID
	out := []func(context.Context) error{
		func(ctx context.Context) error { _, _ = a.StrongAuthBlocked(ctx, actor, org); return nil },
		func(ctx context.Context) error { _, _ = a.SSOBlocked(ctx, actor, org); return nil },
		func(ctx context.Context) error { _, _ = a.SessionTooOld(ctx, actor, org); return nil },
		func(ctx context.Context) error {
			if HasOrigin(ctx) {
				_, _ = a.readNetworks(ctx, actor, org)
			}
			return nil
		},
		func(ctx context.Context) error {
			if !actor.Admin {
				_, _ = a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: actor.ID})
			}
			return nil
		},
	}
	if t := actor.Token; t != nil && !t.Pending {
		out = append(out,
			func(ctx context.Context) error { _, _ = a.readTokenCut(ctx, actor, org); return nil },
			func(ctx context.Context) error { _, _ = a.readTokenShut(ctx, actor, org); return nil })
	}
	if res.Kind == KindProject {
		out = append(out, func(ctx context.Context) error {
			if t := actor.Token; t.dated() {
				_, _, _ = a.outOfDays(ctx, t, org, []uuid.UUID{res.ProjectID})
			}
			return nil
		}, func(ctx context.Context) error {
			_, _ = a.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: res.ProjectID, UserID: &actor.ID})
			return nil
		})
	}
	return out
}
