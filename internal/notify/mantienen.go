package notify

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// KindAnalysis: un informe de análisis trae resultados de seguridad graves de los que no se había avisado
// (internal/analysis). Lo deja directo en la bandeja de quien mantiene, sin evento (ni webhooks del Hub ni actividad).
const KindAnalysis Kind = "analisis-grave"

// KindRuleSkipped: un cambio entró saltándose una regla del tronco (internal/congelacion/saltadas.go). Como el de análisis, va
// directo a la bandeja de quien mantiene.
const KindRuleSkipped Kind = "regla-saltada"

// KindPassRequest: alguien pide un pase para una congelación, o la respuesta a quien lo pidió (internal/congelacion/peticiones.go).
const KindPassRequest Kind = "pase"

// KindCredit: quien mantiene anotó a mano una ayuda tuya o de tu agente (internal/community/reconocidas.go). Va directo a la
// bandeja, sin evento, para que sepas que puedes quitarte.
const KindCredit Kind = "reconocimiento"

// Maintainers son las personas que mantienen el proyecto y pueden entrar cambios en él: de la organización, con rol directo o
// por un equipo. ctx no debe llevar la sesión de quien hace la petición (authz.WithSession(ctx, nil)).
func Maintainers(ctx context.Context, q store.Querier, az *authz.Authorizer, p store.Project) ([]uuid.UUID, error) {
	return peopleWho(ctx, q, az, p, authz.ProjectSettings, authz.ProjectLand)
}

// Admins son las personas que deciden quién ve el proyecto: dueñas de la organización o del proyecto, también por un equipo.
// ctx, como en Maintainers, sin la sesión de quien hace la petición.
func Admins(ctx context.Context, q store.Querier, az *authz.Authorizer, p store.Project) ([]uuid.UUID, error) {
	return peopleWho(ctx, q, az, p, authz.ProjectVisibility)
}

// peopleWho son las personas activas con acceso al proyecto que pueden todo lo de need.
func peopleWho(ctx context.Context, q store.Querier, az *authz.Authorizer, p store.Project, need ...authz.Action) ([]uuid.UUID, error) {
	accounts, err := Reachable(ctx, q, p)
	if err != nil {
		return nil, err
	}
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	var out []uuid.UUID
	for _, u := range accounts {
		actor := authz.ActorOf(u)
		res := authz.ProjectRes(p)
		if u.DisabledAt.Valid || !actor.IsHuman() || slices.ContainsFunc(need, func(a authz.Action) bool { return !az.Can(ctx, actor, a, res) }) {
			continue
		}
		out = append(out, u.ID)
	}
	return out, nil
}

// Reachable son las cuentas que llegan al proyecto por la organización, un rol directo o un equipo, cada una una vez y sin mirar
// qué puede cada cual.
func Reachable(ctx context.Context, q store.Querier, p store.Project) ([]store.User, error) {
	var candidates []uuid.UUID
	members, err := q.ListOrgMemberIDs(ctx, p.OrgID)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		candidates = append(candidates, m.UserID)
	}
	roles, err := q.ListProjectRoles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		switch {
		case r.UserID != nil:
			candidates = append(candidates, *r.UserID)
		case r.TeamID != nil:
			team, err := q.ListTeamReachMembers(ctx, *r.TeamID) // con los subequipos, que lo heredan
			if err != nil {
				return nil, err
			}
			for _, u := range team {
				candidates = append(candidates, u.ID)
			}
		}
	}
	// Las cuentas, en una sola lectura; lo que puede cada una lo sigue decidiendo authz.
	accounts := map[uuid.UUID]store.User{}
	if len(candidates) > 0 {
		users, err := q.UsersByIDs(ctx, candidates)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			accounts[u.ID] = u
		}
	}
	var out []store.User
	for _, id := range candidates {
		if u, found := accounts[id]; found {
			out = append(out, u)
			delete(accounts, id)
		}
	}
	return out, nil
}
