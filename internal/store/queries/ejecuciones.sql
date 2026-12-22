-- Ejecuciones de tareas en runners (internal/tasks).

-- name: LockTaskRuns :exec
-- Un turno por proyecto: decidir «una en marcha y una esperando» y el tope de las que esperan sin que dos se crucen.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:tareas:' || current_schema() || ':' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CreateTaskRun :one
INSERT INTO task_runs (project_id, task, tx, fingerprint, params, secret_names, trigger_kind, actor_id, actor_name)
VALUES (sqlc.arg(project_id), sqlc.arg(task), sqlc.arg(tx), sqlc.arg(fingerprint), sqlc.arg(params), sqlc.arg(secret_names),
        sqlc.arg(trigger_kind), sqlc.narg(actor_id), sqlc.arg(actor_name))
RETURNING *;

-- name: GetTaskRun :one
SELECT * FROM task_runs WHERE id = sqlc.arg(id);

-- name: GetTaskRunProject :one
-- El buzón llega sin organización: antes de fijarla hay que saber de qué proyecto es la ejecución.
SELECT p.id AS project_id, p.org_id FROM task_runs r JOIN projects p ON p.id = r.project_id WHERE r.id = sqlc.arg(id);

-- name: ListTaskRuns :many
-- Las últimas del proyecto; task vacío: de todas las tareas.
SELECT * FROM task_runs WHERE project_id = sqlc.arg(project_id) AND (sqlc.arg(task)::text = '' OR task = sqlc.arg(task)::text)
ORDER BY created_at DESC, id LIMIT sqlc.arg(max_rows);

-- name: LatestTaskRuns :many
SELECT DISTINCT ON (task) * FROM task_runs WHERE project_id = sqlc.arg(project_id) ORDER BY task, created_at DESC, id;

-- name: CountWaitingTaskRuns :one
SELECT count(*)::int FROM task_runs WHERE project_id = sqlc.arg(project_id) AND state = 'queued';

-- name: GetTaskMark :one
SELECT tx, at FROM task_marks WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND kind = sqlc.arg(kind);

-- name: SetTaskMark :exec
INSERT INTO task_marks (project_id, task, kind, tx) VALUES (sqlc.arg(project_id), sqlc.arg(task), sqlc.arg(kind), sqlc.arg(tx))
ON CONFLICT (project_id, task, kind) DO UPDATE SET tx = GREATEST(task_marks.tx, EXCLUDED.tx), at = now();

-- name: CountRanAutoTaskRuns :one
-- Las que llegaron a correr: una sustituida mientras esperaba no cuenta.
SELECT count(*) FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND trigger_kind IN ('land', 'green') AND created_at > sqlc.arg(since)
  AND (started_at IS NOT NULL OR state IN ('running', 'ok', 'failed'));

-- name: ListAutoTaskRuns :many
-- Las vivas que lanzaron `land` o `green` de una tarea.
SELECT * FROM task_runs WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task)
    AND trigger_kind IN ('land', 'green') AND state IN ('queued', 'running')
ORDER BY created_at, id;

-- name: ListActiveTaskRuns :many
-- Lo que hay que seguir, lo más atrasado primero.
SELECT * FROM task_runs WHERE state IN ('queued', 'running') ORDER BY checked_at NULLS FIRST, created_at LIMIT sqlc.arg(max_rows);

-- name: ClaimTaskRunCheck :execrows
-- Quien gana pregunta a jigd; los demás usan lo anotado.
UPDATE task_runs SET checked_at = now()
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running') AND (checked_at IS NULL OR checked_at < sqlc.arg(before));

-- name: ClaimTaskDispatch :execrows
UPDATE task_runs SET dispatched_at = now()
WHERE id = sqlc.arg(id) AND state = 'queued' AND job_id = '' AND cancel_at IS NULL
  AND (dispatched_at IS NULL OR dispatched_at < sqlc.arg(before));

-- name: SetTaskRunJob :execrows
UPDATE task_runs SET job_id = sqlc.arg(job_id) WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: StartTaskRun :execrows
UPDATE task_runs SET state = 'running', runner_id = sqlc.narg(runner_id), runner_name = sqlc.arg(runner_name),
    started_at = COALESCE(started_at, now())
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: FinishTaskRun :execrows
UPDATE task_runs SET state = sqlc.arg(state), exit_code = sqlc.narg(exit_code), timed_out = sqlc.arg(timed_out),
    duration_ms = sqlc.narg(duration_ms), output = sqlc.arg(output), finished_at = now(), delivered = NULL,
    detail = CASE WHEN sqlc.arg(detail)::text = '' THEN detail ELSE sqlc.arg(detail)::text END
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: RequestTaskCancel :execrows
UPDATE task_runs SET cancel_at = now() WHERE id = sqlc.arg(id) AND state IN ('queued', 'running') AND cancel_at IS NULL;

-- name: TakeTaskSecrets :execrows
UPDATE task_runs SET secrets_at = now() WHERE id = sqlc.arg(id) AND secrets_at IS NULL AND state IN ('queued', 'running')
  AND cancel_at IS NULL;

-- name: SetTaskRunDelivered :execrows
UPDATE task_runs SET delivered = sqlc.arg(delivered) WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: DeleteTaskRun :execrows
-- Solo una terminada: su registro y sus archivos se van con ella.
DELETE FROM task_runs WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND state NOT IN ('queued', 'running');

-- name: SetTaskRunDetail :exec
UPDATE task_runs SET detail = sqlc.arg(detail) WHERE id = sqlc.arg(id);

-- name: AddTaskLogChunk :execrows
INSERT INTO task_run_log (run_id, pos, data) VALUES (sqlc.arg(run_id), sqlc.arg(pos), sqlc.arg(data)) ON CONFLICT DO NOTHING;

-- name: AdvanceTaskLog :execrows
-- El registro solo avanza: un trozo que empieza antes de lo ya recibido no entra. La fila queda bloqueada hasta el final de la
-- transacción, así que dos envíos a la vez no se solapan.
UPDATE task_runs SET log_bytes = sqlc.arg(end_pos)::bigint, log_chunks = log_chunks + 1
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running') AND log_bytes <= sqlc.arg(start_pos)::bigint
  AND log_chunks < sqlc.arg(max_chunks)::int;

-- name: TrimTaskLog :execrows
-- Quita lo del medio: lo que no es del principio ni llega al final.
DELETE FROM task_run_log WHERE run_id = sqlc.arg(run_id) AND pos >= sqlc.arg(head_end)::bigint
  AND pos + octet_length(data) <= sqlc.arg(tail_start)::bigint;

-- name: MarkTaskLogTrimmed :exec
UPDATE task_runs SET log_trimmed = true WHERE id = sqlc.arg(id) AND NOT log_trimmed;

-- name: ListTaskLog :many
SELECT pos, data FROM task_run_log WHERE run_id = sqlc.arg(run_id) AND pos >= sqlc.arg(from_pos) ORDER BY pos LIMIT sqlc.arg(max_rows);

-- name: ListTaskLogTail :many
-- Los últimos trozos, el más nuevo primero.
SELECT pos, data FROM task_run_log WHERE run_id = sqlc.arg(run_id) ORDER BY pos DESC LIMIT sqlc.arg(max_rows);

-- name: SumOtherTaskFiles :one
-- Cuántos archivos y cuánto ocupan, sin contar la ruta que se está subiendo (repetirla la reemplaza).
SELECT count(*)::int AS files, COALESCE(sum(size), 0)::bigint AS bytes FROM task_run_files
WHERE run_id = sqlc.arg(run_id) AND path <> sqlc.arg(path);

-- name: PutTaskFile :one
INSERT INTO task_run_files (run_id, path, size, sha256) VALUES (sqlc.arg(run_id), sqlc.arg(path), sqlc.arg(size), sqlc.arg(sha256))
ON CONFLICT (run_id, path) DO UPDATE SET size = EXCLUDED.size, sha256 = EXCLUDED.sha256, created_at = now()
RETURNING *;

-- name: ListTaskFiles :many
SELECT * FROM task_run_files WHERE run_id = sqlc.arg(run_id) ORDER BY path;

-- name: GetTaskFile :one
SELECT * FROM task_run_files WHERE id = sqlc.arg(id) AND run_id = sqlc.arg(run_id);

-- name: ListExpiredTaskFiles :many
SELECT f.id, f.run_id, r.project_id FROM task_run_files f JOIN task_runs r ON r.id = f.run_id
WHERE f.created_at < sqlc.arg(before) ORDER BY f.created_at LIMIT sqlc.arg(max_rows);

-- name: DeleteTaskFile :exec
DELETE FROM task_run_files WHERE id = sqlc.arg(id);

-- name: DeleteOldTaskRuns :many
DELETE FROM task_runs WHERE created_at < sqlc.arg(before) AND state NOT IN ('queued', 'running') RETURNING id, project_id;

-- name: ListTaskProjects :many
-- Los proyectos donde algo puede correr solo: tienen alguna máquina viva asignada.
SELECT DISTINCT p.id FROM projects p
JOIN runner_projects rp ON rp.project_id = p.id JOIN runners r ON r.id = rp.runner_id
WHERE r.revoked_at IS NULL AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL;
