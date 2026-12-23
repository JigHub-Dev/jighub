-- Secretos, aceptaciones y máquinas autorizadas de las tareas (internal/tasks).

-- name: LockTaskProject :one
-- Serializa las altas de secretos de un proyecto para que el tope no se pase con dos a la vez.
SELECT id FROM projects WHERE id = $1 FOR NO KEY UPDATE;

-- name: ListTaskSecrets :many
SELECT s.name, s.created_at, s.updated_at, coalesce(u.handle, '')::text AS updated_by_handle
FROM task_secrets s LEFT JOIN users u ON u.id = s.updated_by
WHERE s.project_id = $1
ORDER BY s.name;

-- name: ListTaskSecretValues :many
SELECT name, sealed FROM task_secrets
WHERE project_id = sqlc.arg(project_id) AND name = ANY(sqlc.arg(names)::text[])
ORDER BY name;

-- name: UpsertTaskSecret :exec
INSERT INTO task_secrets (project_id, name, sealed, updated_by)
VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id, name) DO UPDATE SET sealed = EXCLUDED.sealed, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: DeleteTaskSecret :execrows
DELETE FROM task_secrets WHERE project_id = $1 AND name = $2;

-- name: GetTaskAccept :one
SELECT * FROM task_accepts WHERE project_id = $1 AND task = $2;

-- name: ListTaskAccepts :many
SELECT a.task, a.fingerprint, a.accepted_tx, a.accepted_at, coalesce(u.handle, '')::text AS accepted_by_handle
FROM task_accepts a LEFT JOIN users u ON u.id = a.accepted_by
WHERE a.project_id = $1
ORDER BY a.task;

-- name: UpsertTaskAccept :exec
INSERT INTO task_accepts (project_id, task, fingerprint, accepted_tx, accepted_by)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (project_id, task) DO UPDATE
SET fingerprint = EXCLUDED.fingerprint, accepted_tx = EXCLUDED.accepted_tx, accepted_by = EXCLUDED.accepted_by, accepted_at = now();

-- name: DeleteTaskAccept :execrows
DELETE FROM task_accepts WHERE project_id = $1 AND task = $2;

-- name: ListTaskRunners :many
-- Las máquinas del proyecto sin revocar y si pueden recibir secretos.
SELECT r.id, r.name, r.machine_os, r.last_seen_at, (t.runner_id IS NOT NULL)::boolean AS allowed
FROM runner_projects rp
JOIN runners r ON r.id = rp.runner_id
LEFT JOIN task_secret_runners t ON t.project_id = rp.project_id AND t.runner_id = rp.runner_id
WHERE rp.project_id = $1 AND r.revoked_at IS NULL
ORDER BY r.name, r.id;

-- name: AllowTaskRunner :exec
INSERT INTO task_secret_runners (project_id, runner_id, added_by)
VALUES ($1, $2, $3)
ON CONFLICT (project_id, runner_id) DO NOTHING;

-- name: DisallowTaskRunner :execrows
DELETE FROM task_secret_runners WHERE project_id = $1 AND runner_id = $2;

-- name: TaskRunnerAllowed :one
-- La clave foránea a runner_projects ya garantiza que sigue asignada.
SELECT EXISTS (
    SELECT 1 FROM task_secret_runners t JOIN runners r ON r.id = t.runner_id
    WHERE t.project_id = $1 AND t.runner_id = $2 AND r.revoked_at IS NULL
);

-- name: ProjectUsesSecretRunner :one
-- Si alguna máquina asignada al proyecto y sin revocar recibe secretos, de este proyecto o de otro.
SELECT EXISTS (
    SELECT 1 FROM runner_projects rp
    JOIN runners r ON r.id = rp.runner_id
    JOIN task_secret_runners t ON t.runner_id = rp.runner_id
    WHERE rp.project_id = $1 AND r.revoked_at IS NULL
);

-- name: GetTaskRetention :one
SELECT run_days, file_days FROM task_retention WHERE project_id = $1;

-- name: UpsertTaskRetention :exec
INSERT INTO task_retention (project_id, run_days, file_days, updated_by)
VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id) DO UPDATE
SET run_days = EXCLUDED.run_days, file_days = EXCLUDED.file_days, updated_by = EXCLUDED.updated_by, updated_at = now();
