-- Tope de tokens declarados y de tiempo por tarea de la cola (migración 20261237431000_cola_tope_por_tarea.sql,
-- internal/issues/cola_tope.go). Los tokens son los que dice el agente; los segundos, los que lleva tomada.

-- name: QueueCapGet :one
SELECT c.max_tokens, c.max_minutes, c.take_away, c.for_plan, (c.spent_tokens + c.take_tokens)::bigint AS tokens,
    jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz)::bigint AS seconds
FROM issue_queue_caps c LEFT JOIN issue_queue q ON q.issue_id = c.issue_id
WHERE c.issue_id = sqlc.arg(issue_id);

-- name: QueueCapsIn :many
-- Los topes de lo que está en la cola de un proyecto.
SELECT i.number, c.max_tokens, c.max_minutes, c.take_away, c.for_plan, (c.spent_tokens + c.take_tokens)::bigint AS tokens,
    jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz)::bigint AS seconds
FROM issue_queue_caps c JOIN issue_queue q ON q.issue_id = c.issue_id JOIN issues i ON i.id = c.issue_id
WHERE c.project_id = sqlc.arg(project_id) AND (c.max_tokens > 0 OR c.max_minutes > 0);

-- name: QueueCapPut :exec
-- Ponerlo o cambiarlo conserva lo gastado y deja que se avise otra vez.
INSERT INTO issue_queue_caps (issue_id, project_id, max_tokens, max_minutes, take_away, for_plan)
VALUES (sqlc.arg(issue_id), sqlc.arg(project_id), sqlc.arg(max_tokens), sqlc.arg(max_minutes), sqlc.arg(take_away), sqlc.arg(for_plan))
ON CONFLICT (issue_id) DO UPDATE SET max_tokens = EXCLUDED.max_tokens, max_minutes = EXCLUDED.max_minutes, take_away = EXCLUDED.take_away,
    for_plan = EXCLUDED.for_plan, told_at = NULL, updated_at = now();

-- name: QueueCapSpend :exec
-- Lo que el agente dice que lleva en esta toma, en total: nunca baja.
UPDATE issue_queue_caps SET take_tokens = GREATEST(take_tokens, sqlc.arg(tokens)::bigint), updated_at = now()
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueCapReset :exec
-- Volver a ponerlo en la cola da la cuenta nueva, como los intentos.
UPDATE issue_queue_caps SET spent_tokens = 0, spent_seconds = 0, told_at = NULL, updated_at = now() WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueCapDelete :exec
-- Al sacarlo de la cola; el de un plan se queda para las tareas que se pongan después.
DELETE FROM issue_queue_caps WHERE issue_id = sqlc.arg(issue_id) AND NOT for_plan;

-- name: QueueCapsDue :many
-- Lo pasado de su tope sin avisar y, si se quita, lo que aún tiene alguien. Lo que espera las pruebas no cuenta.
SELECT q.issue_id, i.number, q.holder, q.holder_user, q.holder_assigned, q.taken_at, q.progress_done, q.progress_remaining, q.progress_where, q.progress_hidden,
    c.max_tokens, c.max_minutes, c.take_away, (c.spent_tokens + c.take_tokens)::bigint AS tokens,
    jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz)::bigint AS seconds, c.told_at
FROM issue_queue_caps c JOIN issue_queue q ON q.issue_id = c.issue_id JOIN issues i ON i.id = c.issue_id
WHERE c.project_id = sqlc.arg(project_id) AND i.state = 'open' AND (c.told_at IS NULL OR c.take_away AND q.holder <> '')
  AND jighub_cola_pasada(c.max_tokens, c.spent_tokens + c.take_tokens, c.max_minutes,
      jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz))
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
FOR UPDATE OF q, i SKIP LOCKED;

-- name: QueueCapTold :exec
UPDATE issue_queue_caps SET told_at = sqlc.arg(now)::timestamptz WHERE issue_id = sqlc.arg(issue_id) AND told_at IS NULL;

-- name: QueueCapProjects :many
-- Los proyectos con algo que QueueCapsDue devolvería, para la pasada de fondo.
SELECT p.id, p.org_id, p.slug::text AS slug, o.slug::text AS org_slug
FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id IN (
    SELECT c.project_id FROM issue_queue_caps c JOIN issue_queue q ON q.issue_id = c.issue_id JOIN issues i ON i.id = c.issue_id
    WHERE i.state = 'open' AND (c.told_at IS NULL OR c.take_away AND q.holder <> '')
      AND jighub_cola_pasada(c.max_tokens, c.spent_tokens + c.take_tokens, c.max_minutes,
          jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz))
      AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending'))
ORDER BY p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueCapsOver :many
-- Lo pasado de su tope, para «me toca revisar».
SELECT c.project_id, i.number, i.title, COALESCE(c.told_at, q.taken_at, q.added_at)::timestamptz AS since
FROM issue_queue_caps c JOIN issue_queue q ON q.issue_id = c.issue_id JOIN issues i ON i.id = c.issue_id
WHERE c.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND i.state = 'open'
  AND jighub_cola_pasada(c.max_tokens, c.spent_tokens + c.take_tokens, c.max_minutes,
      jighub_cola_segundos(c.spent_seconds, q.taken_at, sqlc.arg(now)::timestamptz))
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
ORDER BY since, c.project_id, i.number
LIMIT sqlc.arg(max_rows)::int;
