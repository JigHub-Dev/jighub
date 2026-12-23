-- Alertas de atasco del enjambre (internal/atasco, docs/diseno/ALERTAS-DE-ATASCO.md). Las lecturas de una persona pasan antes
-- por el permiso de miembro; la comprobación corre en segundo plano con la organización de cada proyecto.

-- name: StallSettings :one
SELECT * FROM stall_alert_settings WHERE project_id = $1;

-- name: StallSettingsSet :exec
INSERT INTO stall_alert_settings (project_id, no_land_minutes, red_minutes, revert_percent, repeat_count, runner_minutes, updated_by)
VALUES (sqlc.arg(project_id), sqlc.arg(no_land_minutes), sqlc.arg(red_minutes), sqlc.arg(revert_percent), sqlc.arg(repeat_count), sqlc.arg(runner_minutes),
    sqlc.narg(updated_by))
ON CONFLICT (project_id) DO UPDATE SET no_land_minutes = EXCLUDED.no_land_minutes, red_minutes = EXCLUDED.red_minutes,
    revert_percent = EXCLUDED.revert_percent, repeat_count = EXCLUDED.repeat_count, runner_minutes = EXCLUDED.runner_minutes,
    updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: StallCandidates :many
-- Los proyectos en los que puede haber algo atascado: con cambios recientes, con trabajo en la cola, con una tarea esperando
-- máquina o con una alerta abierta.
SELECT p.id FROM projects p
WHERE EXISTS (SELECT 1 FROM trunk_index t WHERE t.project_id = p.id AND t.landed_at >= sqlc.arg(since)::timestamptz)
   OR EXISTS (SELECT 1 FROM issue_queue q WHERE q.project_id = p.id)
   OR EXISTS (SELECT 1 FROM task_runs r WHERE r.project_id = p.id AND r.state = 'queued')
   OR EXISTS (SELECT 1 FROM stall_alerts a WHERE a.project_id = p.id AND a.closed_at IS NULL);

-- name: StallOpenAlerts :many
SELECT * FROM stall_alerts WHERE project_id = $1 AND closed_at IS NULL ORDER BY since_at, id;

-- name: StallAlertList :many
-- Las abiertas primero y después las últimas cerradas.
SELECT * FROM stall_alerts WHERE project_id = sqlc.arg(project_id)
ORDER BY (closed_at IS NULL) DESC, opened_at DESC, id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: StallAlertOpen :one
-- Sin fila: ya había un episodio abierto de eso.
INSERT INTO stall_alerts (project_id, kind, subject, title, detail, path, quiet, since_at)
VALUES (sqlc.arg(project_id), sqlc.arg(kind), sqlc.arg(subject), sqlc.arg(title), sqlc.arg(detail), sqlc.arg(path), sqlc.arg(quiet),
    sqlc.arg(since_at)::timestamptz)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: StallAlertUpdate :exec
UPDATE stall_alerts SET title = sqlc.arg(title), detail = sqlc.arg(detail) WHERE id = sqlc.arg(id);

-- name: StallAlertClose :exec
UPDATE stall_alerts SET closed_at = sqlc.arg(closed_at)::timestamptz WHERE id = sqlc.arg(id) AND closed_at IS NULL;

-- name: StallAlertDrop :exec
-- No se pudo avisar: se quita para que la pasada siguiente lo abra y avise.
DELETE FROM stall_alerts WHERE id = $1;

-- name: StallAlertPrune :exec
DELETE FROM stall_alerts WHERE project_id = sqlc.arg(project_id) AND closed_at < sqlc.arg(before)::timestamptz;

-- name: StallWatch :one
SELECT * FROM stall_watch WHERE project_id = $1;

-- name: StallWatchSet :exec
INSERT INTO stall_watch (project_id, event_cursor, conflicts, working_since, checked_at)
VALUES (sqlc.arg(project_id), sqlc.arg(event_cursor), sqlc.arg(conflicts), sqlc.narg(working_since), sqlc.arg(checked_at)::timestamptz)
ON CONFLICT (project_id) DO UPDATE SET event_cursor = EXCLUDED.event_cursor, conflicts = EXCLUDED.conflicts,
    working_since = EXCLUDED.working_since, checked_at = EXCLUDED.checked_at;

-- name: StallQueueWork :one
-- El trabajo de la cola de agentes que alguien puede o está haciendo, y desde cuándo está el más viejo. Con el reparto pausado,
-- lo libre no es trabajo que nadie pueda hacer.
SELECT count(*)::int AS queued, min(q.added_at)::timestamptz AS oldest
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open' AND NOT q.changed
  AND q.tries < COALESCE(s.max_tries, sqlc.arg(max_tries)::int)
  AND (s.paused_at IS NULL OR q.holder <> '')
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending');

-- name: StallIssueStreaks :many
-- Los issues de la cola que llevan al menos min_tries intentos seguidos sin salir.
SELECT i.number, q.tries, COALESCE(s.max_tries, sqlc.arg(max_tries)::int)::int AS max_tries
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open' AND q.tries >= sqlc.arg(min_tries)::int
ORDER BY q.tries DESC, i.number
LIMIT 20;

-- name: StallRunnerQueue :one
-- Las tareas que jig ya tiene en su cola y ninguna máquina ha tomado: cuántas y la que más lleva. Las que esperan a otra tarea
-- o su turno todavía no están en la cola.
SELECT count(*) OVER ()::int AS waiting, task, tx, dispatched_at FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND state = 'queued' AND job_id <> '' AND cancel_at IS NULL AND dispatched_at IS NOT NULL
ORDER BY dispatched_at, id LIMIT 1;
