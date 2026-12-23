package community

// Quién sigue a una cuenta y a quién sigue ella, para la web y la API. Solo sale lo que se deja listar: ni perfiles ocultos,
// ni agentes sin publicar, ni organizaciones que quien mira no ve, ni cuentas con un bloqueo de por medio con quien mira.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// FollowEntry es una línea de una de las dos listas.
type FollowEntry struct {
	Kind        string // person, agent u org
	Handle      string
	DisplayName string
}

// FollowListMax es cuántas cuentas y cuántas organizaciones trae como mucho una lista, las más recientes primero.
const FollowListMax = 500

// $1 la cuenta de la lista, $2 la raíz de quien mira (NULL sin cuenta), $3 el tope. El bloqueo de un agente es el de su
// responsable.
const followersSQL = `
SELECT u.handle, u.display_name, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id
FROM follows f JOIN users u ON u.id = f.follower_id
WHERE f.followee_user_id = $1 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL` + notBlockedWithViewer + `
ORDER BY f.created_at DESC, u.handle LIMIT $3`

const followingSQL = `
SELECT u.handle, u.display_name, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id
FROM follows f JOIN users u ON u.id = f.followee_user_id
WHERE f.follower_id = $1 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL` + notBlockedWithViewer + `
ORDER BY f.created_at DESC, u.handle LIMIT $3`

const notBlockedWithViewer = `
  AND ($2::uuid IS NULL OR NOT EXISTS (SELECT 1 FROM user_blocks ub
        WHERE (ub.blocker_id = $2 AND ub.blocked_id = coalesce(u.responsible_user_id, u.id))
           OR (ub.blocked_id = $2 AND ub.blocker_id = coalesce(u.responsible_user_id, u.id))))`

// blockRoot es la raíz de quien mira para los bloqueos; nil sin cuenta.
func (s *Service) blockRoot(ctx context.Context, actor authz.Actor) (*uuid.UUID, error) {
	if actor.IsAnonymous() {
		return nil, nil
	}
	u, err := s.q.GetUser(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	root := Root(u)
	return &root, nil
}

func (s *Service) followAccounts(ctx context.Context, actor authz.Actor, query string, of uuid.UUID) ([]FollowEntry, error) {
	root, err := s.blockRoot(ctx, actor)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, query, of, root, FollowListMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row struct {
		e                   FollowEntry
		hidden, agentPublic bool
		responsibleOrg      *uuid.UUID
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.e.Handle, &r.e.DisplayName, &r.e.Kind, &r.hidden, &r.agentPublic, &r.responsibleOrg); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // AgentListed consulta otra vez
	out := []FollowEntry{}
	for _, r := range all {
		if r.e.Kind == "agent" && !s.AgentListed(ctx, r.agentPublic, r.responsibleOrg) || r.e.Kind != "agent" && r.hidden {
			continue
		}
		out = append(out, r.e)
	}
	return out, nil
}

// Followers son las cuentas que siguen a who. Quien llama ya comprobó que actor ve el perfil de who.
func (s *Service) Followers(ctx context.Context, actor authz.Actor, who uuid.UUID) ([]FollowEntry, error) {
	return s.followAccounts(ctx, actor, followersSQL, who)
}

// Following son las cuentas y organizaciones que sigue who, las cuentas primero. Seguir algo privado no lo publica. Quien
// llama ya comprobó que actor ve el perfil de who.
func (s *Service) Following(ctx context.Context, actor authz.Actor, who uuid.UUID) ([]FollowEntry, error) {
	out, err := s.followAccounts(ctx, actor, followingSQL, who)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT o.id, o.slug, o.name FROM follows f JOIN organizations o ON o.id = f.followee_org_id
		WHERE f.follower_id = $1 ORDER BY f.created_at DESC, o.slug LIMIT $2`, who, FollowListMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type org struct {
		id         uuid.UUID
		slug, name string
	}
	var orgs []org
	for rows.Next() {
		var o org
		if err := rows.Scan(&o.id, &o.slug, &o.name); err != nil {
			return nil, err
		}
		orgs = append(orgs, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, o := range orgs {
		shown, err := s.OrgShown(ctx, actor, o.id)
		if err != nil {
			return nil, err
		}
		if shown {
			out = append(out, FollowEntry{Kind: "org", Handle: o.slug, DisplayName: o.name})
		}
	}
	return out, nil
}
