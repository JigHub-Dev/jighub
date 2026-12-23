-- Lo que un plan sin cola dejó apuntado para cuando su tarea entre (migración 20261237500000_cola_apuntado.sql,
-- internal/issues/cola_apuntado.go). Cuenta solo mientras el issue siga en el proyecto en que se apuntó.

-- name: QueueHintPut :exec
INSERT INTO issue_queue_hints (issue_id, project_id, needs, folders, size, level)
VALUES (sqlc.arg(issue_id), sqlc.arg(project_id), sqlc.arg(needs)::text[], sqlc.arg(folders)::text[], sqlc.arg(size), sqlc.arg(level))
ON CONFLICT (issue_id) DO UPDATE SET project_id = EXCLUDED.project_id, needs = EXCLUDED.needs, folders = EXCLUDED.folders,
    size = EXCLUDED.size, level = EXCLUDED.level;

-- name: QueueHintTake :one
DELETE FROM issue_queue_hints WHERE issue_id = sqlc.arg(issue_id) AND project_id = sqlc.arg(project_id)
RETURNING needs, folders, size, level;
