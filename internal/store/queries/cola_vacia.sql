-- El aviso de que la cola de un proyecto quedó sin tareas (internal/issues/cola_vacia.go). «Pendiente» es lo que alguien tiene
-- tomado o lo que aún se puede repartir: ni cambiado desde que se puso ni con los intentos agotados.

-- name: QueueDrainArm :exec
-- Los proyectos con algo pendiente quedan por avisar cuando se vacíen. La primera vez lo terminado se cuenta desde lo más
-- viejo que espera.
INSERT INTO issue_queue_drain AS d (project_id, armed, counted_from)
SELECT q.project_id, true, min(q.added_at)::timestamptz FROM issue_queue q LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.holder <> '' OR (NOT q.changed AND q.tries < COALESCE(s.max_tries, sqlc.arg(max_tries)::int))
GROUP BY q.project_id
ON CONFLICT (project_id) DO UPDATE SET armed = true, empty_since = NULL WHERE NOT d.armed OR d.empty_since IS NOT NULL;

-- name: QueueDrainEmpty :exec
-- Anota desde cuándo no queda nada pendiente en los que están por avisar.
UPDATE issue_queue_drain d SET empty_since = sqlc.arg(now)::timestamptz
WHERE d.armed AND d.empty_since IS NULL AND NOT EXISTS (
    SELECT 1 FROM issue_queue q LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
    WHERE q.project_id = d.project_id AND (q.holder <> '' OR (NOT q.changed AND q.tries < COALESCE(s.max_tries, sqlc.arg(max_tries)::int))));

-- name: QueueDrainDue :many
-- Los que llevan vacíos desde antes de `before`.
SELECT p.id, p.org_id, p.slug::text AS slug, o.slug::text AS org_slug, d.counted_from, d.empty_since::timestamptz AS empty_since,
    d.told_at, (p.archived_at IS NOT NULL)::boolean AS archived
FROM issue_queue_drain d JOIN projects p ON p.id = d.project_id JOIN organizations o ON o.id = p.org_id
WHERE d.armed AND d.empty_since <= sqlc.arg(before)::timestamptz
ORDER BY d.empty_since LIMIT sqlc.arg(max_rows)::int;

-- name: QueueDrainCounts :one
-- Lo terminado desde `since`, lo que sigue en la cola con los intentos agotados y cuánto de ello falló desde entonces.
SELECT
    (SELECT count(DISTINCT t.issue_id) FROM issue_queue_done t WHERE t.project_id = sqlc.arg(project_id) AND t.done_at > sqlc.arg(since)::timestamptz)::int AS done,
    count(q.issue_id)::int AS exhausted,
    (count(q.issue_id) FILTER (WHERE q.released_at > sqlc.arg(since)::timestamptz))::int AS newly_exhausted
FROM (SELECT 1) one
LEFT JOIN issue_queue q ON q.project_id = sqlc.arg(project_id) AND q.holder = ''
    AND q.tries >= COALESCE((SELECT s.max_tries FROM issue_queue_settings s WHERE s.project_id = sqlc.arg(project_id)), sqlc.arg(max_tries)::int);

-- name: QueueDrainAdders :many
-- Quién puso lo terminado desde `since` y lo que se quedó en la cola.
SELECT t.added_by::uuid AS user_id FROM issue_queue_done t
WHERE t.project_id = sqlc.arg(project_id) AND t.done_at > sqlc.arg(since)::timestamptz AND t.added_by IS NOT NULL
UNION
SELECT q.added_by::uuid FROM issue_queue q WHERE q.project_id = sqlc.arg(project_id) AND q.added_by IS NOT NULL;

-- name: QueueDrainDisarm :exec
-- Da el vaciado por visto. Si entretanto volvió a haber algo (empty_since ya es otro), no toca nada.
UPDATE issue_queue_drain SET armed = false, counted_from = empty_since, empty_since = NULL, told_at = COALESCE(sqlc.narg(told)::timestamptz, told_at)
WHERE project_id = sqlc.arg(project_id) AND empty_since = sqlc.arg(empty_since)::timestamptz;
