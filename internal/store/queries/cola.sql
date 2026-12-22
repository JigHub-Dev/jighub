-- La cola de trabajo para agentes (migración 20261231620100_cola_de_agentes.sql, internal/issues/cola.go).
-- «Pendiente de pruebas» es un `fixes` que ya entró y espera @verde: ese issue no se reparte, no caduca ni cuenta para los topes.

-- name: QueuePut :execrows
INSERT INTO issue_queue (issue_id, project_id, priority, added_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (issue_id) DO UPDATE SET priority = EXCLUDED.priority, added_by = EXCLUDED.added_by, changed = false, released_by = '', release_reason = '', released_at = NULL;

-- name: QueueCount :one
SELECT count(*) FROM issue_queue WHERE project_id = $1;

-- name: QueueRemove :one
DELETE FROM issue_queue WHERE issue_id = $1 RETURNING holder, holder_assigned;

-- name: QueueEntry :one
SELECT holder, holder_user, holder_owner, holder_assigned FROM issue_queue WHERE issue_id = $1 FOR UPDATE;

-- name: QueuePeek :one
SELECT priority, holder FROM issue_queue WHERE issue_id = $1;

-- name: QueueNext :one
-- El siguiente que puede tomar `agent`: abierto, sin cambios desde que se puso, no soltado por él, sin otro asignado, sin
-- bloqueador abierto y sin pendiente de pruebas. Lo que otra transacción tiene en la mano se salta.
SELECT i.id, i.number
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder = '' AND NOT q.changed AND i.state = 'open'
  AND lower(q.released_by) <> lower(sqlc.arg(agent)::text)
  AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) <> lower(sqlc.arg(agent)::text))
  AND NOT EXISTS (SELECT 1 FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
ORDER BY q.priority DESC, q.added_at, i.number
LIMIT 1
FOR UPDATE OF q, i SKIP LOCKED;

-- name: QueueHeld :one
SELECT
    count(*) FILTER (WHERE lower(q.holder) = lower(sqlc.arg(agent)::text) AND q.holder_owner = sqlc.arg(owner)::uuid) AS by_agent,
    count(*) FILTER (WHERE q.holder_owner = sqlc.arg(owner)::uuid) AS by_owner,
    count(*) AS total
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder <> ''
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending');

-- name: QueueTake :exec
UPDATE issue_queue SET holder = sqlc.arg(holder), holder_user = sqlc.arg(holder_user), holder_owner = sqlc.arg(holder_owner),
    holder_assigned = sqlc.arg(assigned), taken_at = sqlc.arg(now)::timestamptz, expires_at = sqlc.arg(expires)::timestamptz,
    released_by = '', release_reason = '', released_at = NULL
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueRenew :exec
-- Nunca acorta: con una pregunta esperando, el plazo ya es más largo (preguntas.sql).
UPDATE issue_queue SET expires_at = GREATEST(expires_at, sqlc.arg(expires)::timestamptz) WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueFree :exec
UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL, expires_at = NULL,
    released_by = sqlc.arg(released_by), release_reason = sqlc.arg(reason), released_at = sqlc.arg(now)::timestamptz
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueExpired :many
SELECT q.issue_id, i.number, q.holder, q.holder_assigned
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder <> '' AND q.expires_at <= sqlc.arg(now)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
FOR UPDATE OF q, i SKIP LOCKED;

-- name: QueueExpiredProjects :many
-- Los proyectos que tienen algo que devolver a la cola, para la pasada de fondo. Mismas condiciones que QueueExpired.
SELECT p.id, p.org_id, p.slug::text AS slug, o.slug::text AS org_slug
FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id IN (
    SELECT q.project_id FROM issue_queue q JOIN issues i ON i.id = q.issue_id
    WHERE q.holder <> '' AND q.expires_at <= sqlc.arg(now)::timestamptz
      AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending'))
ORDER BY p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueList :many
-- Lo tomado primero; lo libre, en el orden en que se reparte.
SELECT i.number, i.title, q.priority, q.added_at, q.changed, q.holder, q.holder_user, q.holder_owner, q.taken_at, q.expires_at,
    q.released_by, q.release_reason,
    EXISTS (SELECT 1 FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')::boolean AS blocked,
    EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')::boolean AS awaiting,
    COALESCE((SELECT string_agg(a.name, ', ' ORDER BY a.name) FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) <> lower(q.holder)), '')::text AS others,
    COALESCE(u.handle::text, '')::text AS added_by_handle
FROM issue_queue q JOIN issues i ON i.id = q.issue_id LEFT JOIN users u ON u.id = q.added_by
WHERE q.project_id = $1 AND i.state = 'open'
ORDER BY (q.holder = ''), q.priority DESC, q.added_at, i.number;
