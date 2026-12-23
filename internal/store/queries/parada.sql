-- name: InsertProjectHalt :execrows
INSERT INTO project_halts (project_id, halted_by, reason, halted_at)
VALUES (sqlc.arg(project_id), sqlc.arg(by_user)::uuid, sqlc.arg(reason)::text, sqlc.arg(at)::timestamptz)
ON CONFLICT (project_id) DO NOTHING;

-- name: DeleteProjectHalt :execrows
DELETE FROM project_halts WHERE project_id = $1;

-- name: GetProjectHalt :one
SELECT h.reason, h.halted_at, COALESCE(u.handle::text, '')::text AS by_handle
FROM project_halts h LEFT JOIN users u ON u.id = h.halted_by
WHERE h.project_id = $1;

-- name: ListProjectHalts :many
SELECT project_id, reason, halted_at FROM project_halts
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[])
ORDER BY halted_at;

-- name: SetAgentHalt :execrows
UPDATE users SET halted_at = sqlc.arg(at)::timestamptz, halted_by = sqlc.arg(by_user)::uuid, halt_reason = sqlc.arg(reason)::text, updated_at = now()
WHERE id = sqlc.arg(id) AND kind = 'agent' AND halted_at IS NULL AND deleted_at IS NULL;

-- name: ClearAgentHalt :execrows
UPDATE users SET halted_at = NULL, halted_by = NULL, halt_reason = '', updated_at = now()
WHERE id = sqlc.arg(id) AND kind = 'agent' AND halted_at IS NOT NULL;
