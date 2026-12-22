package automations

// Una regla creada o encendida con un token queda limitada a él: se guarda lo que el token alcanzaba y en cada pasada vale lo
// más estrecho entre eso, lo que el token alcanza hoy y lo que la cuenta puede hoy. Token revocado o vencido: la regla se apaga.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const (
	tokenPersonal = "pat"   // token personal o de agente (api_tokens)
	tokenApp      = "oauth" // token de una aplicación: se sigue su autorización (oauth_grants), que dura más que cada token
)

// tokenLimit es el alcance guardado con la regla. Kind vacío: se creó o se encendió con una sesión.
type tokenLimit struct {
	Kind     string
	Ref      *uuid.UUID // el token personal o la autorización de la aplicación
	Perms    []string
	Projects []uuid.UUID // vacío: el token no estaba limitado a proyectos
	Orgs     []uuid.UUID
}

// limitOf es lo que se guarda al crear o encender una regla. Sin token solo vale la sesión de una persona: es lo único que deja
// una regla sin límite. Un token que no es personal ni de una aplicación no sirve: no habría cómo saber si sigue vivo.
func (s *Service) limitOf(ctx context.Context, actor authz.Actor) (tokenLimit, error) {
	t := actor.Token
	if t == nil {
		if !actor.IsHuman() {
			return tokenLimit{}, ErrForbidden
		}
		return tokenLimit{}, nil
	}
	var l tokenLimit
	for p, on := range t.Permissions {
		if on {
			l.Perms = append(l.Perms, string(p))
		}
	}
	slices.Sort(l.Perms)
	l.Projects, l.Orgs = ids(t.ProjectIDs), ids(t.OrgIDs)
	all := rls.Maintenance(ctx, "automatizaciones: con qué token se guarda la regla")
	var ref uuid.UUID
	err := s.pool.QueryRow(all, `SELECT id FROM api_tokens WHERE id = $1 AND user_id = $2`, t.ID, actor.ID).Scan(&ref)
	l.Kind = tokenPersonal
	if errors.Is(err, pgx.ErrNoRows) {
		l.Kind = tokenApp
		err = s.pool.QueryRow(all, `SELECT g.id FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE t.id = $1 AND g.user_id = $2`,
			t.ID, actor.ID).Scan(&ref)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenLimit{}, ErrForbidden
	}
	l.Ref = &ref
	return l, err
}

func ids(set map[uuid.UUID]bool) []uuid.UUID {
	var out []uuid.UUID
	for id, on := range set {
		if on {
			out = append(out, id)
		}
	}
	return out
}

func idSet(list []uuid.UUID) map[uuid.UUID]bool {
	if len(list) == 0 {
		return nil
	}
	set := make(map[uuid.UUID]bool, len(list))
	for _, id := range list {
		set[id] = true
	}
	return set
}

// limited devuelve con qué se comprueba una regla que vino de un token: quien responde por ella con el alcance que se guardó y
// con el que el token tiene hoy. Tienen que valer los dos (y la cuenta sola): manda lo más estrecho. Sin token no devuelve
// ninguno. Dice false si el token ya no existe, se revocó o venció.
func (s *Service) limited(ctx context.Context, owner authz.Actor, l tokenLimit) ([]authz.Actor, bool, error) {
	if l.Kind == "" {
		return nil, true, nil
	}
	if l.Ref == nil {
		return nil, false, nil
	}
	all := rls.Maintenance(ctx, "automatizaciones: el token de la regla sigue vivo")
	var live authz.TokenScope
	switch l.Kind {
	case tokenPersonal:
		t := store.ApiToken{ID: *l.Ref}
		err := s.pool.QueryRow(all, `SELECT permissions, project_ids, created_by, created_at, expires_at FROM api_tokens
WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL AND expires_at > $3`, *l.Ref, owner.ID, s.now()).Scan(&t.Permissions, &t.ProjectIds, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		live = tokens.ScopeOf(t)
	case tokenApp:
		var app uuid.UUID
		var perms []string
		var projects, orgs []uuid.UUID
		var born time.Time // para el tope de días de las reglas de organización (authz/reglas.go)
		// La autorización vive mientras le quede un token sin vencer: el de acceso o el de refresco sin gastar.
		err := s.pool.QueryRow(all, `SELECT a.id, array(SELECT unnest(g.scopes) INTERSECT SELECT unnest(a.scopes)), g.project_ids, g.org_ids, g.created_at
FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id
WHERE g.id = $1 AND g.user_id = $2 AND g.revoked_at IS NULL
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.used_at IS NULL AND t.expires_at > $3)
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))`,
			*l.Ref, owner.ID, s.now()).Scan(&app, &perms, &projects, &orgs, &born)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		denied, err := s.q.OAuthDeniedOrgsForApp(all, app)
		if err != nil {
			return nil, false, err
		}
		live = authz.TokenScope{ID: *l.Ref, Permissions: map[authz.Action]bool{}, ProjectIDs: idSet(projects), OrgIDs: idSet(orgs), DenyOrgs: idSet(denied), Born: born}
		for _, p := range perms {
			live.Permissions[authz.Action(p)] = true
		}
	default:
		return nil, false, nil
	}
	saved := authz.TokenScope{ID: live.ID, Permissions: map[authz.Action]bool{}, ProjectIDs: idSet(l.Projects), OrgIDs: idSet(l.Orgs),
		DenyOrgs: live.DenyOrgs, Issuer: live.Issuer}
	for _, p := range l.Perms {
		saved.Permissions[authz.Action(p)] = true
	}
	return []authz.Actor{owner.WithToken(saved), owner.WithToken(live)}, true, nil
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
	case ActionAssign:
		needs = append(needs, need{authz.ProjectLand, authz.ProjectRes(p)}) // asignar es ordenar el trabajo, como en la API
	case ActionMove, ActionArchive:
		needs = append(needs, need{authz.OrgProjectCreate, authz.OrgRes(p.OrgID)}) // editar tableros (boards.Access)
	}
	for _, n := range needs {
		d, err := s.authz.Decide(ctx, actor, n.act, n.res)
		if err != nil {
			return err
		}
		if !d.Allowed {
			return ErrForbidden
		}
	}
	return nil
}
