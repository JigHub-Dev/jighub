-- Aprovisionamiento SCIM 2.0: tokens, enlace con el proveedor de identidad y consultas de lectura de Users y Groups.

-- ---- tokens ----

-- name: CreateScimToken :one
INSERT INTO scim_tokens (org_id, name, token_hash, default_role, created_by, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: GetScimTokenByHash :one
-- Solo vale mientras quien lo creó siga siendo dueña de la organización (o administre la instalación).
SELECT t.* FROM scim_tokens t WHERE t.org_id = $1 AND t.token_hash = $2 AND t.revoked_at IS NULL AND t.expires_at > now()
  AND (t.created_by IS NULL OR EXISTS (
    SELECT 1 FROM users u WHERE u.id = t.created_by AND u.disabled_at IS NULL AND (u.is_instance_admin
        OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = t.org_id AND m.user_id = u.id AND m.role = 'owner'))));

-- Las mismas condiciones por id: se vuelve a mirar ya con el cerrojo de acceso tomado.
-- name: ScimTokenAlive :one
SELECT EXISTS (SELECT 1 FROM scim_tokens t WHERE t.id = $1 AND t.revoked_at IS NULL AND t.expires_at > now()
  AND (t.created_by IS NULL OR EXISTS (
    SELECT 1 FROM users u WHERE u.id = t.created_by AND u.disabled_at IS NULL AND (u.is_instance_admin
        OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = t.org_id AND m.user_id = u.id AND m.role = 'owner')))));

-- Anota el último uso como mucho una vez por minuto: así leer no escribe en cada petición.
-- name: TouchScimToken :exec
UPDATE scim_tokens SET last_used_at = now(), last_used_ip = $2
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: ListScimTokens :many
SELECT * FROM scim_tokens WHERE org_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC LIMIT 20;

-- name: CountActiveScimTokens :one
SELECT count(*)::int FROM scim_tokens WHERE org_id = $1 AND revoked_at IS NULL AND expires_at > now();

-- name: RevokeScimToken :execrows
UPDATE scim_tokens SET revoked_at = now(), revoked_by = $3 WHERE id = $1 AND org_id = $2 AND revoked_at IS NULL;

-- name: ListScimEvents :many
SELECT a.at, a.action, a.result, a.resource_kind, a.resource_id, a.ip, a.detail
FROM audit_events a
WHERE a.org_id = $1 AND a.action LIKE 'scim.%' AND a.at > now() - interval '30 days'
ORDER BY a.at DESC, a.id DESC LIMIT $2;

-- ---- usuarios ----
-- Una persona está en el alcance de SCIM si es miembro de la organización o si SCIM ya la conoce (aunque esté desactivada).
-- Los agentes nunca aparecen: SCIM no los toca.

-- name: ScimListUsers :many
SELECT u.id, u.handle, u.display_name, u.email, u.created_at, u.updated_at, u.disabled_at,
       coalesce(m.role, '')::text AS member_role, m.created_at AS joined_at,
       r.external_id, r.user_name, coalesce(r.scim_created, false)::boolean AS scim_created, r.stored_role,
       r.updated_at AS link_updated_at, (r.id IS NOT NULL)::boolean AS linked,
       coalesce(r.active, false)::boolean AS link_active,
       coalesce((SELECT u.id = ANY(o.left_by_self) FROM organizations o WHERE o.id = @org_id::uuid), false)::boolean AS left_by_self
FROM users u
LEFT JOIN org_members m ON m.org_id = @org_id::uuid AND m.user_id = u.id
LEFT JOIN scim_resources r ON r.org_id = @org_id::uuid AND r.user_id = u.id
WHERE u.kind = 'person' AND (m.user_id IS NOT NULL OR r.user_id IS NOT NULL)
  AND (sqlc.narg(user_name)::text IS NULL OR lower(coalesce(r.user_name, u.email, u.handle)) = sqlc.narg(user_name)::text)
  AND (sqlc.narg(external_id)::text IS NULL OR r.external_id = sqlc.narg(external_id)::text)
  AND (sqlc.narg(only_id)::uuid IS NULL OR u.id = sqlc.narg(only_id)::uuid)
ORDER BY u.created_at, u.id
LIMIT @lim::int OFFSET @off::int;

-- name: ScimCountUsers :one
SELECT count(*)::int
FROM users u
LEFT JOIN org_members m ON m.org_id = @org_id::uuid AND m.user_id = u.id
LEFT JOIN scim_resources r ON r.org_id = @org_id::uuid AND r.user_id = u.id
WHERE u.kind = 'person' AND (m.user_id IS NOT NULL OR r.user_id IS NOT NULL)
  AND (sqlc.narg(user_name)::text IS NULL OR lower(coalesce(r.user_name, u.email, u.handle)) = sqlc.narg(user_name)::text)
  AND (sqlc.narg(external_id)::text IS NULL OR r.external_id = sqlc.narg(external_id)::text)
  AND (sqlc.narg(only_id)::uuid IS NULL OR u.id = sqlc.narg(only_id)::uuid);

-- La cuenta de una persona (no un agente) con ese correo; la más antigua si hubiera varias.
-- name: ScimFindUserByEmail :one
SELECT * FROM users WHERE kind = 'person' AND lower(email) = lower($1::text) ORDER BY created_at, id LIMIT 1;

-- name: ScimSetDisplayName :exec
UPDATE users SET display_name = $2, updated_at = now() WHERE id = $1;

-- name: ScimUpsertUserLink :exec
INSERT INTO scim_resources (org_id, kind, user_id, external_id, user_name, active, stored_role, scim_created)
VALUES ($1, 'user', $2, $3, $4, $5, $6, $7)
ON CONFLICT (org_id, user_id) DO UPDATE
SET external_id = EXCLUDED.external_id, user_name = EXCLUDED.user_name, active = EXCLUDED.active,
    stored_role = EXCLUDED.stored_role, updated_at = now();

-- name: ScimDeleteProjectRolesOfUser :execrows
DELETE FROM project_roles WHERE org_id = $1 AND user_id = $2;

-- name: CountOtherOrgMemberships :one
SELECT count(*)::int FROM org_members WHERE user_id = $1 AND org_id <> $2;

-- ---- grupos (equipos) ----

-- name: ScimListGroups :many
SELECT t.id, t.slug, t.name, t.created_at, r.external_id, (r.id IS NOT NULL)::boolean AS linked
FROM teams t LEFT JOIN scim_resources r ON r.org_id = t.org_id AND r.team_id = t.id
WHERE t.org_id = @org_id::uuid
  AND (sqlc.narg(display_name)::text IS NULL OR lower(t.name) = sqlc.narg(display_name)::text)
  AND (sqlc.narg(external_id)::text IS NULL OR r.external_id = sqlc.narg(external_id)::text)
  AND (sqlc.narg(only_id)::uuid IS NULL OR t.id = sqlc.narg(only_id)::uuid)
ORDER BY t.created_at, t.id
LIMIT @lim::int OFFSET @off::int;

-- name: ScimCountGroups :one
SELECT count(*)::int
FROM teams t LEFT JOIN scim_resources r ON r.org_id = t.org_id AND r.team_id = t.id
WHERE t.org_id = @org_id::uuid
  AND (sqlc.narg(display_name)::text IS NULL OR lower(t.name) = sqlc.narg(display_name)::text)
  AND (sqlc.narg(external_id)::text IS NULL OR r.external_id = sqlc.narg(external_id)::text)
  AND (sqlc.narg(only_id)::uuid IS NULL OR t.id = sqlc.narg(only_id)::uuid);

-- Las personas de varios equipos (los agentes no cuentan para SCIM).
-- name: ScimGroupMembers :many
SELECT tm.team_id, u.id, u.handle, u.display_name
FROM team_members tm JOIN users u ON u.id = tm.user_id
WHERE tm.org_id = $1 AND tm.team_id = ANY(@team_ids::uuid[]) AND u.kind = 'person'
ORDER BY u.handle;

-- name: ScimRenameTeam :exec
UPDATE teams SET name = $3 WHERE id = $1 AND org_id = $2;

-- name: ScimUpsertTeamLink :exec
INSERT INTO scim_resources (org_id, kind, team_id, external_id, scim_created)
VALUES ($1, 'group', $2, $3, $4)
ON CONFLICT (org_id, team_id) DO UPDATE SET external_id = EXCLUDED.external_id, updated_at = now();

-- Cómo salió la última vez: si fue por su cuenta, el directorio no la vuelve a sumar (si la cuenta no la creó él). Vale
-- también para quien SCIM nunca enlazó, por eso vive en la organización.
-- name: SetOrgLeftBySelf :exec
UPDATE organizations SET left_by_self = CASE WHEN sqlc.arg(departed)::boolean
       THEN array_append(array_remove(left_by_self, sqlc.arg(user_id)::uuid), sqlc.arg(user_id)::uuid)
       ELSE array_remove(left_by_self, sqlc.arg(user_id)::uuid) END
 WHERE id = sqlc.arg(org_id)::uuid;

-- name: LeftOrgBySelf :one
SELECT coalesce((SELECT sqlc.arg(user_id)::uuid = ANY(left_by_self) FROM organizations WHERE id = sqlc.arg(org_id)::uuid), false)::boolean;

-- ¿Ese secreto es de un token de esta organización, valga o no todavía?
-- name: ScimTokenKnown :one
SELECT EXISTS (SELECT 1 FROM scim_tokens WHERE org_id = $1 AND token_hash = $2);
