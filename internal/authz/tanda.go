package authz

// Juzgar a una cuenta en muchos proyectos a la vez (internal/esperapormi) sin una consulta por proyecto. Las reglas son las de
// siempre; solo cambia de dónde salen las filas.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/store"
)

// Tanda devuelve un Authorizer para una sola petición sobre member y projects: lee de golpe sus roles en ellos y no vuelve a
// preguntar lo ya contestado. No se guarda: lo que cambie después no lo ve.
func (a *Authorizer) Tanda(ctx context.Context, member uuid.UUID, projects []store.Project) (*Authorizer, error) {
	// Si a ya es una tanda de member que los trae todos, no se vuelve a preguntar.
	if t, ok := a.q.(*tanda); ok && t.member == member && !slices.ContainsFunc(projects, func(p store.Project) bool { _, known := t.known[p.ID]; return !known }) {
		return a, nil
	}
	t := &tanda{Querier: a.q, member: member, known: map[uuid.UUID]uuid.UUID{}, byOrg: map[uuid.UUID][]uuid.UUID{},
		roles: map[uuid.UUID][]string{}, custom: map[uuid.UUID][]string{}, seen: map[string]answered{}}
	ids := make([]uuid.UUID, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
		t.known[p.ID] = p.OrgID
		t.byOrg[p.OrgID] = append(t.byOrg[p.OrgID], p.ID)
	}
	var roles []store.RolesOfUserOnProjectsRow
	var custom []store.CustomPermissionsOfUserOnProjectsRow
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			roles, err = a.q.RolesOfUserOnProjects(ctx, store.RolesOfUserOnProjectsParams{Projects: ids, Member: member})
			return
		},
		func(ctx context.Context) (err error) {
			custom, err = a.q.CustomPermissionsOfUserOnProjects(ctx, store.CustomPermissionsOfUserOnProjectsParams{Projects: ids, Member: member})
			return
		})
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		t.roles[r.ProjectID] = append(t.roles[r.ProjectID], r.Role)
	}
	for _, r := range custom {
		t.custom[r.ProjectID] = append(t.custom[r.ProjectID], r.Permission)
	}
	return New(t), nil
}

type answered struct {
	v   any
	err error
}

// Recuerda: lo leído por adelantado (juntar.go) queda en la tanda, así que lo de la organización se pregunta en una ida
// también al decidir sobre una tanda.
func (*tanda) Recuerda() {}

type tanda struct {
	store.Querier
	member uuid.UUID
	known  map[uuid.UUID]uuid.UUID // proyecto → organización
	byOrg  map[uuid.UUID][]uuid.UUID
	roles  map[uuid.UUID][]string
	custom map[uuid.UUID][]string
	mu     sync.Mutex
	seen   map[string]answered
}

// once es la respuesta ya dada a name con arg, o la de ask. «Sin filas» también es una respuesta; otro error no se guarda.
func once[T any](t *tanda, name string, arg any, ask func() (T, error)) (T, error) {
	raw, err := json.Marshal(arg)
	if err != nil {
		return ask()
	}
	key := name + string(raw)
	t.mu.Lock()
	r, ok := t.seen[key]
	t.mu.Unlock()
	if ok {
		v, _ := r.v.(T)
		return v, r.err
	}
	// Se pregunta sin el candado: dentro de db.Juntas la consulta espera a las otras ramas, y una de ellas puede estar aquí.
	v, err := ask()
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.seen[key] = answered{v, err}
	}
	return v, err
}

func (t *tanda) RolesOfUserOnProject(ctx context.Context, arg store.RolesOfUserOnProjectParams) ([]string, error) {
	if _, ok := t.known[arg.ProjectID]; ok && arg.UserID != nil && *arg.UserID == t.member {
		return slices.Clone(t.roles[arg.ProjectID]), nil
	}
	return t.Querier.RolesOfUserOnProject(ctx, arg)
}

func (t *tanda) CustomPermissionsOfUserOnProject(ctx context.Context, arg store.CustomPermissionsOfUserOnProjectParams) ([]string, error) {
	if _, ok := t.known[arg.Project]; ok && arg.Member == t.member {
		return slices.Clone(t.custom[arg.Project]), nil
	}
	return t.Querier.CustomPermissionsOfUserOnProject(ctx, arg)
}

// ListTokenDayRules lee una vez las reglas de la organización y de todos sus proyectos de la tanda, y da las que tocan.
func (t *tanda) ListTokenDayRules(ctx context.Context, arg store.ListTokenDayRulesParams) ([]store.ListTokenDayRulesRow, error) {
	if len(arg.Projects) != 1 || t.known[arg.Projects[0]] != arg.OrgID {
		return t.Querier.ListTokenDayRules(ctx, arg)
	}
	all, err := once(t, "ListTokenDayRules", arg.OrgID, func() ([]store.ListTokenDayRulesRow, error) {
		return t.Querier.ListTokenDayRules(ctx, store.ListTokenDayRulesParams{OrgID: arg.OrgID, Projects: t.byOrg[arg.OrgID]})
	})
	if err != nil {
		return nil, err
	}
	var out []store.ListTokenDayRulesRow
	for _, r := range all {
		if r.RuleID == arg.OrgID || r.RuleID == arg.Projects[0] {
			out = append(out, r)
		}
	}
	return out, nil
}

func (t *tanda) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	return once(t, "GetUser", id, func() (store.User, error) { return t.Querier.GetUser(ctx, id) })
}

func (t *tanda) GetOrg(ctx context.Context, id uuid.UUID) (store.Organization, error) {
	return once(t, "GetOrg", id, func() (store.Organization, error) { return t.Querier.GetOrg(ctx, id) })
}

func (t *tanda) GetOrgMemberRole(ctx context.Context, arg store.GetOrgMemberRoleParams) (string, error) {
	return once(t, "GetOrgMemberRole", arg, func() (string, error) { return t.Querier.GetOrgMemberRole(ctx, arg) })
}

func (t *tanda) GetOrgMemberPrivileges(ctx context.Context, org uuid.UUID) (store.OrgMemberPrivilege, error) {
	return once(t, "GetOrgMemberPrivileges", org, func() (store.OrgMemberPrivilege, error) { return t.Querier.GetOrgMemberPrivileges(ctx, org) })
}

func (t *tanda) GetOrgAgentCeiling(ctx context.Context, org uuid.UUID) (string, error) {
	return once(t, "GetOrgAgentCeiling", org, func() (string, error) { return t.Querier.GetOrgAgentCeiling(ctx, org) })
}

func (t *tanda) GetOrgBlockOf(ctx context.Context, arg store.GetOrgBlockOfParams) (store.GetOrgBlockOfRow, error) {
	return once(t, "GetOrgBlockOf", arg, func() (store.GetOrgBlockOfRow, error) { return t.Querier.GetOrgBlockOf(ctx, arg) })
}

func (t *tanda) GetOrgNetworksFor(ctx context.Context, arg store.GetOrgNetworksForParams) (store.GetOrgNetworksForRow, error) {
	return once(t, "GetOrgNetworksFor", arg, func() (store.GetOrgNetworksForRow, error) { return t.Querier.GetOrgNetworksFor(ctx, arg) })
}

func (t *tanda) ListMemberDuties(ctx context.Context, arg store.ListMemberDutiesParams) ([]string, error) {
	v, err := once(t, "ListMemberDuties", arg, func() ([]string, error) { return t.Querier.ListMemberDuties(ctx, arg) })
	return slices.Clone(v), err
}

func (t *tanda) StrongAuthBlocked(ctx context.Context, arg store.StrongAuthBlockedParams) (bool, error) {
	return once(t, "StrongAuthBlocked", arg, func() (bool, error) { return t.Querier.StrongAuthBlocked(ctx, arg) })
}

func (t *tanda) SSOBlocked(ctx context.Context, arg store.SSOBlockedParams) (bool, error) {
	return once(t, "SSOBlocked", arg, func() (bool, error) { return t.Querier.SSOBlocked(ctx, arg) })
}

func (t *tanda) SessionTooOld(ctx context.Context, arg store.SessionTooOldParams) (bool, error) {
	return once(t, "SessionTooOld", arg, func() (bool, error) { return t.Querier.SessionTooOld(ctx, arg) })
}

func (t *tanda) SSOTokenShut(ctx context.Context, arg store.SSOTokenShutParams) (bool, error) {
	return once(t, "SSOTokenShut", arg, func() (bool, error) { return t.Querier.SSOTokenShut(ctx, arg) })
}

func (t *tanda) TokenOrgCut(ctx context.Context, arg store.TokenOrgCutParams) (bool, error) {
	return once(t, "TokenOrgCut", arg, func() (bool, error) { return t.Querier.TokenOrgCut(ctx, arg) })
}
