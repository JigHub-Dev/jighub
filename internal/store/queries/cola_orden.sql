-- Ordenar varios issues de la cola de una vez (internal/issues/cola_orden.go).

-- name: QueueRanking :many
-- La cola abierta de un proyecto en su orden a mano; `ranked` dice a cuáles les puso puesto una persona.
SELECT q.issue_id, i.number, q.priority, (q.manual_rank IS NOT NULL)::boolean AS ranked
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open'
ORDER BY q.priority DESC, q.manual_rank NULLS LAST, q.added_at, i.number;

-- name: QueueSetPriority :exec
-- Solo la prioridad: a diferencia de QueuePut, no da por visto el texto ni devuelve intentos.
UPDATE issue_queue SET priority = sqlc.arg(priority), manual_rank = NULL
WHERE issue_id = sqlc.arg(issue_id) AND priority <> sqlc.arg(priority);
