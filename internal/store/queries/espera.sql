-- «Todo lo que espera de mí» (internal/porrevisar/espera.go). Cada consulta trae lo de esos proyectos; el permiso lo mira quien llama.

-- name: ListHeldContributionsWaiting :many
SELECT h.id, h.project_id, h.kind, h.title, u.handle::text AS author, h.created_at, h.subject_kind, h.subject_key
FROM held_contributions h JOIN users u ON u.id = h.author_id
WHERE h.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND h.state = 'pending'
ORDER BY h.created_at, h.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListStoppedBudgets :many
SELECT b.id, b.project_id, b.period, b.tokens, b.stopped_at, COALESCE(u.handle::text, '')::text AS handle
FROM token_budgets b LEFT JOIN users u ON u.id = b.account_id
WHERE b.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND b.stopped_at IS NOT NULL
ORDER BY b.stopped_at, b.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListExhaustedQueue :many
-- Los que agotaron sus intentos y esperan a que una persona los vuelva a poner (issues.QueueItem.Exhausted).
SELECT q.project_id, i.number, i.title, COALESCE(q.released_at, q.added_at)::timestamptz AS since
FROM issue_queue q
JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND q.holder = '' AND i.state = 'open'
  AND q.tries >= COALESCE(s.max_tries, sqlc.arg(max_tries)::int)
ORDER BY COALESCE(q.released_at, q.added_at), i.number
LIMIT sqlc.arg(max_rows)::int;

-- name: ListLastEventsBySubject :many
-- Cuándo pasó por última vez cada asunto de ese tipo en un proyecto.
SELECT e.subject, max(e.created_at)::timestamptz AS since FROM events e
WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.kind = sqlc.arg(kind)::text
GROUP BY e.subject;
