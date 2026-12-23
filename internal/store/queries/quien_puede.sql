-- «Quién puede qué» (internal/accounts/quien_puede.go). Aquí solo se lee de dónde le viene cada permiso a cada cuenta; qué
-- puede de verdad lo decide internal/authz con estas mismas fuentes (project_roles_live, team_reach, org_members).

-- Las cuentas que tienen algo que ver con la organización: miembros, rol en un proyecto, en un equipo o agentes suyos.
-- name: ListAccessAccounts :many
SELECT u.* FROM users u
WHERE u.deleted_at IS NULL AND (
       EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = u.id)
    OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = u.id)
    OR EXISTS (SELECT 1 FROM team_members tm WHERE tm.org_id = sqlc.arg(org_id)::uuid AND tm.user_id = u.id)
    OR u.responsible_org_id = sqlc.arg(org_id)::uuid)
ORDER BY u.kind DESC, u.handle;

-- name: ListAccessDirectGrants :many
SELECT r.user_id::uuid AS user_id, r.project_id, r.role, r.expires_at, r.next_role, r.created_at,
       coalesce(g.handle, '')::text AS granted_by,
       coalesce(c.name, '')::text AS custom_name, coalesce(c.permissions, '{}')::text[] AS custom_permissions
FROM project_roles_live r
LEFT JOIN users g ON g.id = r.created_by
LEFT JOIN org_custom_roles c ON c.id = r.custom_role_id AND c.org_id = r.org_id AND c.base_role = r.role
WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id IS NOT NULL
ORDER BY r.project_id, r.user_id;

-- Lo que llega por equipo, también heredado del padre: team es el equipo que tiene el rol y member_of donde está apuntada.
-- name: ListAccessTeamGrants :many
SELECT tm.user_id::uuid AS user_id, r.project_id, r.role, t.slug AS team_slug, m.slug AS member_slug,
       EXISTS (SELECT 1 FROM scim_resources s WHERE s.org_id = r.org_id AND s.kind = 'group' AND s.team_id = m.id)::boolean AS from_directory,
       coalesce(c.name, '')::text AS custom_name, coalesce(c.permissions, '{}')::text[] AS custom_permissions
FROM project_roles_live r
LEFT JOIN org_custom_roles c ON c.id = r.custom_role_id AND c.org_id = r.org_id AND c.base_role = r.role
JOIN team_reach tm ON tm.team_id = r.team_id
JOIN teams t ON t.id = r.team_id
JOIN teams m ON m.id = tm.member_of
WHERE r.org_id = sqlc.arg(org_id)::uuid
ORDER BY r.project_id, tm.user_id, t.slug, m.slug;

-- Quién entró con un enlace de invitación (project_id nulo: a la organización).
-- name: ListAccessLinkJoins :many
SELECT x.user_id, i.project_id, x.used_at
FROM org_invitation_uses x JOIN org_invitations i ON i.id = x.invitation_id
WHERE x.org_id = sqlc.arg(org_id)::uuid
ORDER BY x.used_at;

-- Enlaces que todavía dejan entrar a quien los tenga.
-- name: ListAccessPendingLinks :many
SELECT i.id, i.role, i.note, i.project_id, i.expires_at, i.access_expires_at, i.max_uses, i.uses,
       coalesce(b.handle, '')::text AS created_handle
FROM org_invitations i LEFT JOIN users b ON b.id = i.created_by
WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
  AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
ORDER BY i.created_at DESC LIMIT 200;

-- Invitaciones por nombre sin contestar.
-- name: ListAccessPendingInvites :many
SELECT i.id, i.role, i.project_id, i.expires_at, i.access_expires_at, u.handle
FROM org_member_invites i JOIN users u ON u.id = i.user_id
WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.outcome IS NULL AND i.expires_at > now() AND u.deleted_at IS NULL
ORDER BY i.created_at DESC LIMIT 200;

-- ---- credenciales que actúan en la organización ----
-- No dan permisos: cada una puede como mucho lo que su titular. Salen solo las que la organización administra o instaló.

-- Tokens y sesiones de los agentes de la organización (las políticas de CI van aparte).
-- name: ListAccessAgentCredentials :many
SELECT c.id::uuid AS id, c.kind::text AS kind, c.name::text AS name, u.handle, c.project_ids::uuid[] AS project_ids,
       c.created_at::timestamptz AS created_at, c.last_used_at::timestamptz AS last_used_at,
       jighub_token_sin_aprobar(c.id, sqlc.arg(org_id)::uuid)::boolean AS pendiente
FROM agent_credentials c JOIN users u ON u.id = c.user_id
WHERE u.responsible_org_id = sqlc.arg(org_id)::uuid AND c.live AND c.kind <> 'ci'
ORDER BY u.handle, c.name;

-- name: ListAccessCIPolicies :many
SELECT p.id, p.name, u.handle, p.project_id, p.created_at, p.last_used_at, p.expires_at,
       jighub_token_sin_aprobar(p.id, sqlc.arg(org_id)::uuid)::boolean AS pendiente
FROM trust_policies p JOIN users u ON u.id = p.agent_id
WHERE p.org_id = sqlc.arg(org_id)::uuid AND p.enabled AND p.expires_at > now()
ORDER BY p.name;

-- Aplicaciones instaladas en la organización. El último uso es el de una autorización suya de alguien de la organización.
-- name: ListAccessApps :many
SELECT i.app_id, a.name, i.project_ids, i.created_at,
       (SELECT max(g.last_used_at) FROM oauth_grants g
         WHERE g.app_id = i.app_id AND g.revoked_at IS NULL
           AND (i.org_id = ANY(g.org_ids)
             OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = i.org_id AND m.user_id = g.user_id)))::timestamptz AS last_used_at
FROM app_installations i JOIN oauth_apps a ON a.id = i.app_id
WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.removed_at IS NULL
ORDER BY a.name;

-- name: ListAccessRunners :many
SELECT r.id, r.name, u.handle, r.created_at, r.last_seen_at
FROM runners r JOIN users u ON u.id = r.owner_user_id
WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.revoked_at IS NULL
ORDER BY r.name;

-- name: ListAccessScimTokens :many
SELECT t.id, t.name, coalesce(u.handle, '')::text AS handle, t.created_at, t.last_used_at, t.expires_at
FROM scim_tokens t LEFT JOIN users u ON u.id = t.created_by
WHERE t.org_id = sqlc.arg(org_id)::uuid AND t.revoked_at IS NULL AND t.expires_at > now()
ORDER BY t.name;
