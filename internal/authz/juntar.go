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

// AdelantarSobre lee en una ida lo que las reglas van a preguntar de actor sobre res, para quien tiene más que leer a la vez.
// No decide nada ni anota rechazos.
func (a *Authorizer) AdelantarSobre(ctx context.Context, actor Actor, res Resource) {
	a.juntar(ctx, actor, res)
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

// Adelantar es juntar para quien aún no decide nada pero ya sabe de qué organización le van a preguntar (Inicio): así lo lee
// en la misma ida que lo suyo.
func (a *Authorizer) Adelantar(ctx context.Context, actor Actor, org uuid.UUID) {
	a.juntar(ctx, actor, OrgRes(org))
}

// politicas son las tres que la organización impone a una cuenta: dos pasos, SSO y duración de la sesión.
func (a *Authorizer) politicas(actor Actor, org uuid.UUID) []func(context.Context) error {
	return []func(context.Context) error{
		func(ctx context.Context) error { _, _ = a.StrongAuthBlocked(ctx, actor, org); return nil },
		func(ctx context.Context) error { _, _ = a.SSOBlocked(ctx, actor, org); return nil },
		func(ctx context.Context) error { _, _ = a.SessionTooOld(ctx, actor, org); return nil },
	}
}

// juntarOrgs es de cuántas organizaciones de una lista se lee por adelantado: lo recordado tiene tope. El resto va como siempre.
const juntarOrgs = 64

// lecturasDeFicha son lo que credential pregunta en org de la ficha de actor: si la organización la recortó y si le falta
// autorizarla con SSO.
func (a *Authorizer) lecturasDeFicha(actor Actor, org uuid.UUID) []func(context.Context) error {
	if t := actor.Token; t == nil || t.Pending {
		return nil
	}
	return []func(context.Context) error{
		func(ctx context.Context) error { _, _ = a.readTokenCut(ctx, actor, org); return nil },
		func(ctx context.Context) error { _, _ = a.readTokenShut(ctx, actor, org); return nil },
	}
}

// juntarListas lee en una ida las redes, las políticas y lo de la ficha que el filtro de listas (narrowVisible) va a
// preguntar de cada organización de rows; sin esto son hasta seis idas por organización. Con el agente de una persona
// (sponsor), también lo que el filtro pregunta de ella. No decide nada ni anota rechazos.
func (a *Authorizer) juntarListas(ctx context.Context, actor Actor, sponsor *Actor, rows []store.Project, v *visibility) {
	if actor.IsAnonymous() || !db.Remembering(ctx) {
		return
	}
	if _, ok := a.q.(recordando); !ok {
		return
	}
	var reads []func(context.Context) error
	policies, networks, tokens := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	if v.sponsor != nil { // ya se averiguó lo que ve: no se le vuelve a preguntar
		sponsor = nil
	}
	if sponsor != nil && !sponsor.Admin {
		who := sponsor.ID
		reads = append(reads, func(ctx context.Context) error { _, _ = a.q.ListProjectsVisibleTo(ctx, who); return nil })
	}
	for _, p := range rows {
		org := p.OrgID
		if _, done := v.blocked[org]; !done && !policies[org] && len(policies) < juntarOrgs {
			policies[org] = true
			reads = append(reads, a.politicas(actor, org)...)
			if sponsor != nil {
				reads = append(reads, a.politicas(*sponsor, org)...)
			}
		}
		if p.Visibility != VisPublic && !networks[org] && len(networks) < juntarOrgs && unreadNetworks(ctx, actor, org) {
			networks[org] = true
			reads = append(reads, func(ctx context.Context) error { _, _ = a.readNetworks(ctx, actor, org); return nil })
		}
		if _, done := v.shut[org]; !done && p.Visibility != VisPublic && !tokens[org] && len(tokens) < juntarOrgs {
			tokens[org] = true
			reads = append(reads, a.lecturasDeFicha(actor, org)...)
		}
	}
	if len(reads) > 0 {
		_ = db.Juntas(ctx, reads...)
	}
}

// juntarDias lee en una ida el tope de días de cada organización de byOrg, con los mismos proyectos que withinDays pregunta
// después.
func (a *Authorizer) juntarDias(ctx context.Context, t *TokenScope, byOrg map[uuid.UUID][]uuid.UUID) {
	if !db.Remembering(ctx) {
		return
	}
	if _, ok := a.q.(recordando); !ok {
		return
	}
	var reads []func(context.Context) error
	for org, ids := range byOrg {
		if len(reads) == juntarOrgs {
			break
		}
		reads = append(reads, func(ctx context.Context) error { _, _, _ = a.outOfDays(ctx, t, org, ids); return nil })
	}
	_ = db.Juntas(ctx, reads...)
}

// lecturas son lo que shut, fromNetwork, credential y los roles preguntan de actor. Sus errores no cuentan aquí.
func (a *Authorizer) lecturas(actor Actor, res Resource) []func(context.Context) error {
	org := res.OrgID
	out := append(a.politicas(actor, org),
		func(ctx context.Context) error {
			if HasOrigin(ctx) {
				_, _ = a.readNetworks(ctx, actor, org)
			}
			return nil
		})
	if !actor.Admin {
		out = append(out, a.lecturaDeMiembro(actor.ID, org))
	}
	out = append(out, a.lecturasDeFicha(actor, org)...)
	if t := actor.Token; t != nil && actor.Kind == "agent" { // el tope de los agentes y el rol de quien responde por él
		out = append(out, func(ctx context.Context) error { _, _ = a.AgentCeiling(ctx, org); return nil })
		if who := t.Responsible; who != nil {
			out = append(out, a.lecturaDeMiembro(*who, org))
			if res.Kind == KindProject {
				out = append(out, a.lecturaDeAcceso(*who, res.ProjectID))
			}
		}
	}
	if res.Kind == KindProject {
		out = append(out, func(ctx context.Context) error {
			if t := actor.Token; t.dated() {
				_, _, _ = a.outOfDays(ctx, t, org, []uuid.UUID{res.ProjectID})
			}
			return nil
		}, a.lecturaDeAcceso(actor.ID, res.ProjectID))
		if actor.Token != nil && res.Visibility != "" && res.Visibility != VisPrivate { // el permiso base de los miembros
			out = append(out, func(ctx context.Context) error { _, _ = PrivilegesOf(ctx, a.q, org); return nil })
		}
	}
	return out
}

// lecturaDeMiembro y lecturaDeAcceso son lo que ownOrgRole y ownProjectRole preguntan de una cuenta.
func (a *Authorizer) lecturaDeMiembro(user, org uuid.UUID) func(context.Context) error {
	return func(ctx context.Context) error {
		_, _ = a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: user})
		return nil
	}
}

func (a *Authorizer) lecturaDeAcceso(user, project uuid.UUID) func(context.Context) error {
	return func(ctx context.Context) error {
		_, _ = a.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: project, UserID: &user})
		return nil
	}
}
