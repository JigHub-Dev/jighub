-- Moderación de la instalación (docs/COMUNIDAD-WEB.md): bloqueo por organización y apelaciones de toda la instalación.

-- ---- bloqueo por organización ----

-- name: BlockInOrg :exec
INSERT INTO org_blocks (org_id, user_id, reason, created_by, expires_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, user_id) DO UPDATE SET reason = EXCLUDED.reason, created_by = EXCLUDED.created_by,
    expires_at = EXCLUDED.expires_at, created_at = now();

-- name: DeleteExpiredOrgBlocks :many
DELETE FROM org_blocks WHERE expires_at <= now() RETURNING org_id, user_id;

-- name: UnblockInOrg :execrows
DELETE FROM org_blocks WHERE org_id = $1 AND user_id = $2;

-- name: GetOrgBlockOf :one
SELECT b.*, coalesce(c.handle, '') AS created_by_handle
FROM org_blocks b LEFT JOIN users c ON c.id = b.created_by
WHERE b.org_id = $1 AND b.user_id = ANY(@roots::uuid[]) AND (b.expires_at IS NULL OR b.expires_at > now())
ORDER BY b.created_at DESC LIMIT 1;

-- name: ListOrgBlocks :many
SELECT b.org_id, b.user_id, b.reason, b.created_at, b.expires_at, u.handle, u.display_name, u.kind, coalesce(c.handle, '') AS created_by_handle
FROM org_blocks b
JOIN users u ON u.id = b.user_id
LEFT JOIN users c ON c.id = b.created_by
WHERE b.org_id = $1 AND (b.expires_at IS NULL OR b.expires_at > now())
ORDER BY b.created_at DESC;

-- ---- apelaciones de la instalación ----

-- name: ListAppealsOfInstance :many
SELECT a.id, a.sanction_id, a.project_id, a.user_id, a.body, a.state, a.resolution_note, a.created_at, a.resolved_at,
       s.level AS sanction_level, s.note AS sanction_note, s.created_by AS sanction_by, s.created_at AS sanction_at,
       t.handle AS user_handle, t.display_name AS user_name, coalesce(c.handle, '') AS sanction_by_handle, coalesce(r.handle, '') AS resolved_by_handle,
       p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug, o.name AS org_name
FROM appeals a
JOIN sanctions s ON s.id = a.sanction_id
JOIN users t ON t.id = a.user_id
JOIN projects p ON p.id = a.project_id
JOIN organizations o ON o.id = p.org_id
LEFT JOIN users c ON c.id = s.created_by
LEFT JOIN users r ON r.id = a.resolved_by
ORDER BY (a.state = 'abierta') DESC, a.created_at DESC LIMIT $1;

-- name: CountOpenAppealsOfInstance :one
SELECT count(*) FROM appeals WHERE state = 'abierta';

-- ---- límite de interacción de la organización ----

-- name: ActiveOrgInteractionLimit :one
SELECT * FROM org_interaction_limits
WHERE org_id = $1 AND lifted_at IS NULL AND expires_at > now()
ORDER BY created_at DESC LIMIT 1;

-- name: LiftOrgInteractionLimits :execrows
UPDATE org_interaction_limits SET lifted_at = now(), lifted_by = $2
WHERE org_id = $1 AND lifted_at IS NULL AND expires_at > now();

-- name: CreateOrgInteractionLimit :one
INSERT INTO org_interaction_limits (org_id, kind, new_days, reason, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: ListOrgInteractionLimits :many
SELECT l.*, coalesce(c.handle, '') AS created_by_handle, coalesce(x.handle, '') AS lifted_by_handle
FROM org_interaction_limits l
LEFT JOIN users c ON c.id = l.created_by
LEFT JOIN users x ON x.id = l.lifted_by
WHERE l.org_id = $1
ORDER BY l.created_at DESC LIMIT $2;
