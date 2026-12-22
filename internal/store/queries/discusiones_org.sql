-- Discusiones de la organización: de qué proyecto salen (org_discussions) y lo que de él se enseña en su página.

-- name: GetOrgDiscussions :one
SELECT * FROM org_discussions WHERE org_id = $1;

-- name: UpsertOrgDiscussions :exec
INSERT INTO org_discussions (org_id, project_id, updated_by) VALUES ($1, $2, $3)
ON CONFLICT (org_id) DO UPDATE SET project_id = excluded.project_id, updated_by = excluded.updated_by, updated_at = now();

-- name: DeleteOrgDiscussions :exec
DELETE FROM org_discussions WHERE org_id = $1;

-- Las fijadas primero y después los anuncios, de lo más nuevo a lo más viejo. Lo oculto por moderación no sale.
-- name: ListOrgDiscussionHighlights :many
SELECT d.number, d.title, d.pinned, d.created_at, c.name AS category_name
FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
WHERE d.project_id = $1 AND NOT d.hidden AND (d.pinned OR c.kind = 'anuncio')
ORDER BY d.pinned DESC, d.created_at DESC
LIMIT 6;
