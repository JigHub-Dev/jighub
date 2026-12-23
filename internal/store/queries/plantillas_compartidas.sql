-- Plantillas de respuesta de un proyecto o de una organización (internal/replies/shared.go).

-- Las de la organización y, con project_id, también las de ese proyecto; primero las del proyecto.
-- name: ListSharedReplies :many
SELECT * FROM shared_replies
WHERE org_id = sqlc.arg(org_id) AND (project_id IS NULL OR project_id = sqlc.narg(project_id)::uuid)
ORDER BY (project_id IS NULL), lower(title), id;

-- name: GetSharedReply :one
SELECT * FROM shared_replies WHERE id = $1 AND org_id = $2;

-- Sin fila devuelta, se llegó al tope de ese proyecto o de la organización.
-- name: CreateSharedReply :one
INSERT INTO shared_replies (org_id, project_id, title, body)
SELECT sqlc.arg(org_id)::uuid, sqlc.narg(project_id)::uuid, sqlc.arg(title)::text, sqlc.arg(body)::text
WHERE (SELECT count(*) FROM shared_replies
       WHERE org_id = sqlc.arg(org_id)::uuid AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid) < sqlc.arg(max_total)::int
RETURNING *;

-- name: UpdateSharedReply :one
UPDATE shared_replies SET title = $3, body = $4, updated_at = now()
WHERE id = $1 AND org_id = $2
RETURNING *;

-- name: DeleteSharedReply :execrows
DELETE FROM shared_replies WHERE id = $1 AND org_id = $2;
