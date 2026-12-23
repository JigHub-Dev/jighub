-- Administración de la instalación: lecturas y cambios que solo hace su administrador (ver internal/accounts/admin.go).

-- name: AdminCounts :one
SELECT
    (SELECT count(*) FROM users WHERE kind = 'person' AND disabled_at IS NULL)::int AS persons,
    (SELECT count(*) FROM users WHERE kind = 'agent' AND disabled_at IS NULL)::int AS agents,
    (SELECT count(*) FROM users WHERE disabled_at IS NOT NULL AND deleted_at IS NULL)::int AS disabled,
    (SELECT count(*) FROM users WHERE is_instance_admin AND disabled_at IS NULL)::int AS admins,
    (SELECT count(*) FROM organizations)::int AS orgs,
    (SELECT count(*) FROM projects)::int AS projects,
    (SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND expires_at > now())::int AS tokens,
    (SELECT count(*) FROM sessions WHERE expires_at > now() AND last_seen_at > now() - interval '14 days')::int AS sessions;

-- name: ActiveSigningKey :one
SELECT kid, created_at FROM signing_keys WHERE retire_at IS NULL ORDER BY created_at DESC LIMIT 1;

-- name: AdminListUsers :many
SELECT u.*,
       (SELECT count(*) FROM org_members m WHERE m.user_id = u.id)::int AS orgs,
       (SELECT count(*) FROM sessions s WHERE s.user_id = u.id AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days')::int AS sessions,
       (SELECT count(*) FROM api_tokens t WHERE t.user_id = u.id AND t.revoked_at IS NULL AND t.expires_at > now())::int AS tokens
FROM users u
WHERE u.deleted_at IS NULL
  AND (sqlc.narg(q)::text IS NULL OR strpos(lower(u.handle || ' ' || u.display_name || ' ' || coalesce(u.email, '')), lower(sqlc.narg(q)::text)) > 0)
  AND (sqlc.narg(kind)::text IS NULL OR u.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(since)::timestamptz IS NULL OR u.created_at > sqlc.narg(since)::timestamptz)
  AND (sqlc.narg(state)::text IS NULL
       OR (sqlc.narg(state)::text = 'activa' AND u.disabled_at IS NULL)
       OR (sqlc.narg(state)::text = 'desactivada' AND u.disabled_at IS NOT NULL)
       OR (sqlc.narg(state)::text = 'administradora' AND u.is_instance_admin))
ORDER BY u.handle
LIMIT @lim::int OFFSET @off::int;

-- name: AdminDeleteSessionsOfUser :execrows
DELETE FROM sessions WHERE user_id = $1;

-- Bloquea a los administradores activos mientras se decide si se puede quitar a uno (evita que dos cambios a la vez dejen la instalación sin ninguno).
-- name: LockActiveInstanceAdmins :many
SELECT id FROM users WHERE is_instance_admin AND disabled_at IS NULL ORDER BY id FOR UPDATE;

-- name: AdminListOrgs :many
SELECT o.id, o.slug, o.name, o.created_at,
       (SELECT count(*) FROM org_members m WHERE m.org_id = o.id)::int AS members,
       (SELECT count(*) FROM projects p WHERE p.org_id = o.id)::int AS projects,
       coalesce((SELECT string_agg(u.handle, ', ' ORDER BY u.handle) FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = o.id AND m.role = 'owner' AND u.disabled_at IS NULL), '')::text AS owners
FROM organizations o
WHERE (sqlc.narg(q)::text IS NULL OR strpos(lower(o.slug || ' ' || o.name), lower(sqlc.narg(q)::text)) > 0)
ORDER BY o.slug;
