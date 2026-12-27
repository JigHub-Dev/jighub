// Package diferido es el alcance de lo que actúa más tarde en nombre de una cuenta. Solo depende de authz, rls y store: lo
// usan paquetes que internal/tokens importa.
package diferido

// Lo que actúa más tarde en nombre de una cuenta (reglas automáticas, issues repetidos, avisos de filtros y de búsquedas
// guardadas) queda limitado al token con el que se creó o se encendió: se guarda lo que alcanzaba y en cada pasada vale lo más
// estrecho entre eso, lo que el token alcanza hoy y lo que la cuenta puede hoy. Token revocado o vencido: se apaga.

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
)

const (
	Personal = "pat"   // token personal o de agente (api_tokens)
	App      = "oauth" // token de una aplicación: se sigue su autorización (oauth_grants), que dura más que cada token
)

// ErrNoLimit es un token que no es personal ni de una aplicación: no habría cómo saber si sigue vivo.
var ErrNoLimit = errors.New("este token no puede dejar nada actuando más tarde: usa uno personal o de agente") // idioma: no

// Limit es el alcance guardado. Kind vacío: se hizo con una sesión y no hay más límite que el de la cuenta.
type Limit struct {
	Kind     string
	Ref      *uuid.UUID // el token personal o la autorización de la aplicación
	Perms    []string
	Projects []uuid.UUID // vacío: el token no estaba limitado a proyectos
	Orgs     []uuid.UUID
}

// Of es lo que se guarda cuando quien pide trae el token t; sin token, nada.
func Of(ctx context.Context, db store.DBTX, user uuid.UUID, t *authz.TokenScope) (Limit, error) {
	if t == nil {
		return Limit{}, nil
	}
	var l Limit
	for p, on := range t.Permissions {
		if on {
			l.Perms = append(l.Perms, string(p))
		}
	}
	slices.Sort(l.Perms)
	l.Projects, l.Orgs = limitIDs(t.ProjectIDs), limitIDs(t.OrgIDs)
	all := rls.Maintenance(ctx, "lo diferido: con qué token se guarda") // idioma: no
	var ref uuid.UUID
	err := db.QueryRow(all, `SELECT id FROM api_tokens WHERE id = $1 AND user_id = $2`, t.ID, user).Scan(&ref)
	l.Kind = Personal
	if errors.Is(err, pgx.ErrNoRows) {
		l.Kind = App
		err = db.QueryRow(all, `SELECT g.id FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE t.id = $1 AND g.user_id = $2`,
			t.ID, user).Scan(&ref)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Limit{}, ErrNoLimit
	}
	l.Ref = &ref
	return l, err
}

func limitIDs(set map[uuid.UUID]bool) []uuid.UUID {
	var out []uuid.UUID
	for id, on := range set {
		if on {
			out = append(out, id)
		}
	}
	return out
}

func limitSet(list []uuid.UUID) map[uuid.UUID]bool {
	if len(list) == 0 {
		return nil
	}
	set := make(map[uuid.UUID]bool, len(list))
	for _, id := range list {
		set[id] = true
	}
	return set
}

// Actors devuelve con qué se comprueba lo que vino de un token: owner con el alcance que se guardó y con el que el token
// tiene hoy. Tienen que valer los dos (y la cuenta sola): manda lo más estrecho. Sin límite no devuelve ninguno. Dice false si
// el token ya no existe, se revocó o venció.
func Actors(ctx context.Context, db store.DBTX, now time.Time, owner authz.Actor, l Limit) ([]authz.Actor, bool, error) {
	if l.Kind == "" {
		return nil, true, nil
	}
	if l.Ref == nil {
		return nil, false, nil
	}
	all := rls.Maintenance(ctx, "lo diferido: su token sigue vivo") // idioma: no
	var live authz.TokenScope
	switch l.Kind {
	case Personal:
		t := store.ApiToken{ID: *l.Ref}
		err := db.QueryRow(all, `SELECT permissions, project_ids, created_by, created_at, expires_at FROM api_tokens
WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL AND expires_at > $3`, *l.Ref, owner.ID, now).Scan(&t.Permissions, &t.ProjectIds, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		live = ScopeOf(t)
	case App:
		var app uuid.UUID
		var perms []string
		var projects, orgs []uuid.UUID
		var born time.Time // para el tope de días de las reglas de organización (authz/reglas.go)
		// La autorización vive mientras le quede un token sin vencer: el de acceso o el de refresco sin gastar.
		err := db.QueryRow(all, `SELECT a.id, array(SELECT unnest(g.scopes) INTERSECT SELECT unnest(a.scopes)), g.project_ids, g.org_ids, g.created_at
FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id
WHERE g.id = $1 AND g.user_id = $2 AND g.revoked_at IS NULL
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.used_at IS NULL AND t.expires_at > $3)
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))`,
			*l.Ref, owner.ID, now).Scan(&app, &perms, &projects, &orgs, &born)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		denied, err := store.New(db).OAuthDeniedOrgsForApp(all, app)
		if err != nil {
			return nil, false, err
		}
		live = authz.TokenScope{ID: *l.Ref, Permissions: map[authz.Action]bool{}, ProjectIDs: limitSet(projects), OrgIDs: limitSet(orgs), DenyOrgs: limitSet(denied), Born: born}
		for _, p := range perms {
			live.Permissions[authz.Action(p)] = true
		}
	default:
		return nil, false, nil
	}
	saved := authz.TokenScope{ID: live.ID, Permissions: map[authz.Action]bool{}, ProjectIDs: limitSet(l.Projects), OrgIDs: limitSet(l.Orgs),
		DenyOrgs: live.DenyOrgs, Issuer: live.Issuer}
	for _, p := range l.Perms {
		saved.Permissions[authz.Action(p)] = true
	}
	return []authz.Actor{owner.WithToken(saved), owner.WithToken(live)}, true, nil
}

// AllRead dice si todos los actores (los de Actors) pueden leer el proyecto; sin actores, sí. Se pregunta sin la sesión ni
// la red de quien esté haciendo la petición.
func AllRead(ctx context.Context, q store.Querier, actors []authz.Actor, project uuid.UUID) (bool, error) {
	if len(actors) == 0 {
		return true, nil
	}
	p, err := q.GetProjectByID(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	az, ctx := authz.New(q), authz.WithoutOrigin(authz.WithSession(ctx, nil))
	for _, a := range actors {
		d, err := az.Decide(ctx, a, authz.ProjectRead, authz.ProjectRes(p))
		if err != nil || !d.Allowed {
			return false, err
		}
	}
	return true, nil
}

// ScopeOf es lo que alcanza un token personal o de agente.
func ScopeOf(t store.ApiToken) authz.TokenScope {
	issuer := uuid.Nil
	if t.CreatedBy != nil {
		issuer = *t.CreatedBy
	}
	sc := authz.TokenScope{ID: t.ID, Permissions: map[authz.Action]bool{}, Issuer: &issuer, Born: t.CreatedAt.Time, Expires: t.ExpiresAt.Time,
		DeployEnvironments: t.DeployEnvironments}
	for _, p := range t.Permissions {
		sc.Permissions[authz.Action(p)] = true
	}
	if len(t.ProjectIds) > 0 {
		sc.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range t.ProjectIds {
			sc.ProjectIDs[id] = true
		}
	}
	return sc
}
