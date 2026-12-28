-- Ejecuciones de tareas en runners (internal/tasks).

-- name: LockTaskRuns :exec
-- Un turno por proyecto: decidir «una en marcha y una esperando» y el tope de las que esperan sin que dos se crucen.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:tareas:' || current_schema() || ':' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CreateTaskRun :one
INSERT INTO task_runs (project_id, task, tx, fingerprint, params, secret_names, trigger_kind, actor_id, actor_name, environment, replaces_tx,
                       concurrency_group, needs)
VALUES (sqlc.arg(project_id), sqlc.arg(task), sqlc.arg(tx), sqlc.arg(fingerprint), sqlc.arg(params), sqlc.arg(secret_names),
        sqlc.arg(trigger_kind), sqlc.narg(actor_id), sqlc.arg(actor_name), sqlc.arg(environment), sqlc.narg(replaces_tx),
        sqlc.arg(concurrency_group), COALESCE(sqlc.arg(needs)::text[], '{}'))
RETURNING *;

-- name: GetTaskRun :one
SELECT * FROM task_runs WHERE id = sqlc.arg(id);

-- name: GetTaskRunProject :one
-- El buzón llega sin organización: antes de fijarla hay que saber de qué proyecto es la ejecución.
SELECT p.id AS project_id, p.org_id FROM task_runs r JOIN projects p ON p.id = r.project_id WHERE r.id = sqlc.arg(id);

-- name: ListTaskRuns :many
-- Las últimas del proyecto. Cada filtro vacío (o tx 0) no acota.
SELECT * FROM task_runs
WHERE project_id = sqlc.arg(project_id)
  AND (sqlc.arg(task)::text = '' OR task = sqlc.arg(task)::text)
  AND (sqlc.arg(state)::text = '' OR state = sqlc.arg(state)::text)
  AND (sqlc.arg(actor_name)::text = '' OR actor_name = sqlc.arg(actor_name)::text)
  AND (sqlc.arg(tx)::bigint = 0 OR tx = sqlc.arg(tx)::bigint)
  AND (sqlc.arg(kind)::text = '' OR trigger_kind = sqlc.arg(kind)::text
       OR sqlc.arg(kind)::text = 'auto' AND trigger_kind NOT IN ('manual', 'repeat'))
ORDER BY created_at DESC, id LIMIT sqlc.arg(max_rows);

-- name: LastFinishedTaskRun :one
-- La última que llegó a un resultado (cancelar no lo es): lo que enseña la insignia de la tarea.
SELECT state, tx FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND state IN ('ok', 'failed', 'expired', 'lost')
ORDER BY finished_at DESC, id LIMIT 1;

-- name: LatestTaskRuns :many
SELECT DISTINCT ON (task) * FROM task_runs WHERE project_id = sqlc.arg(project_id) ORDER BY task, created_at DESC, id;

-- name: CountWaitingTaskRuns :one
SELECT count(*)::int FROM task_runs WHERE project_id = sqlc.arg(project_id) AND state = 'queued';

-- name: GetTaskMark :one
SELECT tx, at FROM task_marks WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND kind = sqlc.arg(kind);

-- name: SetTaskMark :exec
INSERT INTO task_marks (project_id, task, kind, tx) VALUES (sqlc.arg(project_id), sqlc.arg(task), sqlc.arg(kind), sqlc.arg(tx))
ON CONFLICT (project_id, task, kind) DO UPDATE SET tx = GREATEST(task_marks.tx, EXCLUDED.tx), at = now();

-- name: SetDeployMark :exec
-- Lo último que una tarea puso en un entorno. Se queda aunque la ejecución se borre; a diferencia de las otras marcas, baja.
INSERT INTO task_marks (project_id, task, kind, tx) VALUES (sqlc.arg(project_id), sqlc.arg(task), 'deploy:' || sqlc.arg(environment)::text, sqlc.arg(tx))
ON CONFLICT (project_id, task, kind) DO UPDATE SET tx = EXCLUDED.tx, at = now();

-- name: AddTaskAsker :exec
-- Quien pidió una tarea que espera aprobación, para contarle qué se decidió. Vive en task_marks con kind 'pide:<cuenta>'.
INSERT INTO task_marks (project_id, task, kind, tx)
VALUES (sqlc.arg(project_id), sqlc.arg(task), 'pide:' || sqlc.arg(user_id)::uuid::text, sqlc.arg(tx))
ON CONFLICT (project_id, task, kind) DO UPDATE SET tx = EXCLUDED.tx, at = now();

-- name: TakeTaskAskers :many
DELETE FROM task_marks WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND kind LIKE 'pide:%' RETURNING kind;

-- name: PreviousAutoTaskRunState :one
-- Cómo acabó la anterior que salió sola de esa tarea: una racha de fallos se cuenta una vez.
SELECT state FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND id <> sqlc.arg(id)
  AND trigger_kind NOT IN ('manual', 'repeat') AND state IN ('ok', 'failed', 'expired', 'lost')
ORDER BY finished_at DESC, id LIMIT 1;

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
-- Toma el turno de enviar. En un grupo de concurrencia solo lo tiene una: se pide con LockTaskRuns tomado y el índice
-- task_runs_turn_idx lo garantiza además. Quien todavía no lo tiene espera a que hayan salido bien en su @N las tareas que
-- pide, a que nadie tenga el turno y a que no haya otra más antigua que ya pueda tomarlo.
UPDATE task_runs AS r SET dispatched_at = now()
WHERE r.id = sqlc.arg(id) AND r.state = 'queued' AND r.job_id = '' AND r.cancel_at IS NULL
  AND (r.dispatched_at IS NULL OR r.dispatched_at < sqlc.arg(before))
  AND (r.dispatched_at IS NOT NULL
       OR r.needs <@ ARRAY(SELECT d.task FROM task_runs d WHERE d.project_id = r.project_id AND d.tx = r.tx AND d.state = 'ok'))
  AND (r.concurrency_group = '' OR r.dispatched_at IS NOT NULL OR NOT EXISTS (
      SELECT 1 FROM task_runs o
      WHERE o.project_id = r.project_id AND o.concurrency_group = r.concurrency_group AND o.id <> r.id
        AND o.state IN ('queued', 'running')
        AND (o.dispatched_at IS NOT NULL OR o.cancel_at IS NULL
             AND o.needs <@ ARRAY(SELECT n.task FROM task_runs n WHERE n.project_id = o.project_id AND n.tx = o.tx AND n.state = 'ok')
             AND (o.created_at < r.created_at OR o.created_at = r.created_at AND o.id < r.id))));

-- name: GetTaskTurn :one
-- Quién va delante de una ejecución en su grupo: la que tiene el turno o, si nadie, la más antigua que lo espera.
SELECT * FROM task_runs AS t
WHERE t.project_id = sqlc.arg(project_id) AND t.concurrency_group = sqlc.arg(concurrency_group) AND t.id <> sqlc.arg(id)
  AND t.state IN ('queued', 'running')
  AND (t.dispatched_at IS NOT NULL OR t.cancel_at IS NULL AND t.created_at < sqlc.arg(created_at)
       AND t.needs <@ ARRAY(SELECT n.task FROM task_runs n WHERE n.project_id = t.project_id AND n.tx = t.tx AND n.state = 'ok'))
ORDER BY (t.dispatched_at IS NULL), t.created_at, t.id LIMIT 1;

-- name: ListNeededTaskRuns :many
-- Cómo van en ese @N las tareas que otra pide antes. Las que no tienen ninguna ejecución no salen.
SELECT task, bool_or(state = 'ok')::boolean AS ok, bool_or(state IN ('queued', 'running'))::boolean AS alive
FROM task_runs WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx) AND task = ANY(sqlc.arg(tasks)::text[])
GROUP BY task;

-- name: LatestTxWithNeeds :one
-- El @N más nuevo, hasta max_tx, en el que todas esas tareas salieron bien. 0: ninguno.
SELECT COALESCE(max(t.tx), 0)::bigint FROM (
    SELECT r.tx FROM task_runs r
    WHERE r.project_id = sqlc.arg(project_id) AND r.task = ANY(sqlc.arg(needs)::text[]) AND r.state = 'ok' AND r.tx <= sqlc.arg(max_tx)::bigint
    GROUP BY r.tx HAVING count(DISTINCT r.task) = cardinality(sqlc.arg(needs)::text[])
) AS t;

-- name: ListUnsentTaskRuns :many
-- Las que esperan sin haberse enviado, por orden de llegada.
SELECT * FROM task_runs WHERE project_id = sqlc.arg(project_id) AND state = 'queued' AND dispatched_at IS NULL AND cancel_at IS NULL
ORDER BY created_at, id;

-- name: SupersedeTaskRun :execrows
-- Una más nueva del grupo ocupa su sitio. Solo si sigue sin enviarse: no hay nada que cortar en jig.
UPDATE task_runs SET state = 'canceled', detail = sqlc.arg(detail), cancel_at = now(), finished_at = now()
WHERE id = sqlc.arg(id) AND state = 'queued' AND dispatched_at IS NULL AND job_id = '';

-- name: SetTaskRunJob :execrows
UPDATE task_runs SET job_id = sqlc.arg(job_id) WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: StartTaskRun :execrows
UPDATE task_runs SET state = 'running', runner_id = sqlc.narg(runner_id), runner_name = sqlc.arg(runner_name),
    started_at = COALESCE(started_at, now())
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: FinishTaskRun :execrows
UPDATE task_runs SET state = sqlc.arg(state), exit_code = sqlc.narg(exit_code), timed_out = sqlc.arg(timed_out),
    duration_ms = sqlc.narg(duration_ms), output = sqlc.arg(output), finished_at = now(), delivered = NULL,
    -- stops: los motivos de una parada por desactivar la cuenta. La cancelada los conserva; la que acabó antes, los suelta.
    detail = CASE WHEN cancel_at IS NOT NULL AND detail = ANY(sqlc.arg(stops)::text[])
                  THEN CASE WHEN sqlc.arg(state) = 'canceled' THEN detail ELSE sqlc.arg(detail)::text END
                  WHEN sqlc.arg(detail)::text = '' THEN detail ELSE sqlc.arg(detail)::text END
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
-- El motivo de una cancelación ya pedida no se pisa.
UPDATE task_runs SET detail = sqlc.arg(detail) WHERE id = sqlc.arg(id) AND (cancel_at IS NULL OR detail = '');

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
-- Los que pasaron del plazo de su proyecto (task_retention) o, sin él, de default_days.
SELECT f.id, f.run_id, r.project_id FROM task_run_files f
JOIN task_runs r ON r.id = f.run_id
LEFT JOIN task_retention t ON t.project_id = r.project_id
WHERE f.created_at < sqlc.arg(now)::timestamptz - COALESCE(t.file_days, sqlc.arg(default_days)::int) * interval '1 day'
ORDER BY f.created_at LIMIT sqlc.arg(max_rows);

-- name: DeleteTaskFile :exec
DELETE FROM task_run_files WHERE id = sqlc.arg(id);

-- name: DeleteOldTaskRuns :many
-- Las terminadas que pasaron del plazo de su proyecto (task_retention) o, sin él, de default_days.
DELETE FROM task_runs AS r
WHERE r.state NOT IN ('queued', 'running')
  AND r.created_at < sqlc.arg(now)::timestamptz - COALESCE(
      (SELECT t.run_days FROM task_retention t WHERE t.project_id = r.project_id), sqlc.arg(default_days)::int) * interval '1 day'
RETURNING r.id, r.project_id;

-- name: ListTaskProjects :many
-- Los proyectos donde algo puede correr solo: tienen alguna máquina viva asignada.
SELECT DISTINCT p.id FROM projects p
JOIN runner_projects rp ON rp.project_id = p.id JOIN runners r ON r.id = rp.runner_id
WHERE r.revoked_at IS NULL AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL;

-- name: SumCleanupTaskRuns :one
-- Lo que saldría al liberar espacio a mano: las terminadas pedidas antes de `before`; con files_only, solo las que tienen archivos.
WITH picked AS (
    SELECT r.id, octet_length(r.output) AS output_bytes FROM task_runs r
    WHERE r.project_id = sqlc.arg(project_id) AND r.state NOT IN ('queued', 'running') AND r.created_at < sqlc.arg(before)
      AND (NOT sqlc.arg(files_only)::boolean OR EXISTS (SELECT 1 FROM task_run_files x WHERE x.run_id = r.id))
)
SELECT
    (SELECT count(*) FROM picked)::int AS runs,
    (SELECT count(*) FROM task_run_files f JOIN picked ON picked.id = f.run_id)::int AS files,
    COALESCE((SELECT sum(f.size) FROM task_run_files f JOIN picked ON picked.id = f.run_id), 0)::bigint AS file_bytes,
    (COALESCE((SELECT sum(octet_length(l.data)) FROM task_run_log l JOIN picked ON picked.id = l.run_id), 0)
   + COALESCE((SELECT sum(picked.output_bytes) FROM picked), 0))::bigint AS log_bytes;

-- name: ListCleanupTaskRuns :many
-- Las mismas, las más viejas primero.
SELECT r.id FROM task_runs r
WHERE r.project_id = sqlc.arg(project_id) AND r.state NOT IN ('queued', 'running') AND r.created_at < sqlc.arg(before)
  AND (NOT sqlc.arg(files_only)::boolean OR EXISTS (SELECT 1 FROM task_run_files x WHERE x.run_id = r.id))
ORDER BY r.created_at, r.id LIMIT sqlc.arg(max_rows);

-- name: DeleteTaskRunFiles :many
DELETE FROM task_run_files WHERE run_id = ANY (sqlc.arg(run_ids)::uuid[]) RETURNING id, run_id;

-- name: LastOKTaskRunBefore :one
-- La última buena de la tarea, con los mismos parámetros, pedida antes: con qué se compara una que falló.
SELECT id, tx, finished_at FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND params = sqlc.arg(params)::jsonb AND state = 'ok'
  AND created_at < sqlc.arg(created_at)
ORDER BY created_at DESC, id LIMIT 1;

-- name: ListMachineOutcomes :many
-- Cómo acabaron, hasta until, las últimas de este proyecto que corrió una máquina. Las de otros proyectos no se miran.
SELECT task, state FROM task_runs
WHERE project_id = sqlc.arg(project_id) AND runner_id = sqlc.arg(runner_id)::uuid AND state IN ('ok', 'failed', 'lost')
  AND finished_at <= sqlc.arg(until)::timestamptz
ORDER BY finished_at DESC, id LIMIT sqlc.arg(max_rows);
