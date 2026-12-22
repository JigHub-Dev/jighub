-- Colaboradores externos de una organización (docs/diseno/colaboradores-externos.md): cuentas con un rol a su nombre en algún
-- proyecto de ella sin ser miembros. Los accesos por equipo no cuentan: en un equipo solo hay miembros.

-- org_agent: un agente del que responde esta misma organización.
-- name: ListOutsideCollaborators :many
SELECT u.id, u.handle, u.display_name, u.kind, u.disabled_at,
       coalesce(resp.handle, '')::text AS responsible,
       coalesce(u.responsible_org_id = sqlc.arg(org_id)::uuid, false)::boolean AS org_agent
  FROM users u
  LEFT JOIN users resp ON resp.id = u.responsible_user_id
 WHERE u.deleted_at IS NULL
   AND EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = u.id)
   AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = u.id)
 ORDER BY u.handle
 LIMIT sqlc.arg(lim)::int OFFSET sqlc.arg(off)::int;

-- name: ListOutsideAccess :many
SELECT r.id AS role_id, u.id AS user_id, r.role, r.created_at, r.expires_at, p.slug, p.name, coalesce(g.handle, '')::text AS granted_by
  FROM project_roles_live r
  JOIN users u ON u.id = r.user_id
  JOIN projects p ON p.id = r.project_id
  LEFT JOIN users g ON g.id = r.created_by
 WHERE r.org_id = sqlc.arg(org_id)::uuid AND u.id = ANY(sqlc.arg(ids)::uuid[])
 ORDER BY p.slug;

-- name: GetOutsideRole :one
SELECT project_id FROM project_roles_live
 WHERE id = sqlc.arg(id)::uuid AND org_id = sqlc.arg(org_id)::uuid AND user_id = sqlc.arg(user_id)::uuid;

-- name: CountDirectRolesInOrg :one
SELECT count(*)::int FROM project_roles_live WHERE org_id = sqlc.arg(org_id)::uuid AND user_id = sqlc.arg(user_id)::uuid;

-- Los enlaces de proyecto sin usar. Como mucho MaxPendingLinks por organización.
-- name: ListOutsideLinks :many
SELECT i.id, i.role, i.note, i.expires_at, i.access_expires_at, p.id AS project_id, p.slug,
       coalesce(b.handle, '')::text AS created_handle, coalesce(c.handle, '')::text AS claimed_handle
  FROM org_invitations i
  JOIN projects p ON p.id = i.project_id
  LEFT JOIN users b ON b.id = i.created_by
  LEFT JOIN users c ON c.id = i.claimed_by
 WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
   AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
 ORDER BY i.created_at DESC
 LIMIT 100;

-- Las invitaciones por nombre a un proyecto que siguen sin contestar.
-- name: ListOutsideNamedInvites :many
SELECT i.id, i.role, i.expires_at, i.access_expires_at, u.handle, u.kind, p.id AS project_id, p.slug
  FROM org_member_invites i
  JOIN users u ON u.id = i.user_id
  JOIN projects p ON p.id = i.project_id
 WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.outcome IS NULL AND i.expires_at > now() AND u.deleted_at IS NULL
   AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
 ORDER BY i.created_at DESC
 LIMIT 100;
