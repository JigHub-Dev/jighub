-- Cuánto costó un issue o un plan (internal/issues/coste.go). Quién puede verlo (miembros) lo comprueba quien llama.

-- name: CostIssues :many
SELECT id, number, title, state, close_reason FROM issues
WHERE project_id = sqlc.arg(project_id) AND number = ANY(sqlc.arg(numbers)::int[])
ORDER BY number;

-- name: CostAttempts :many
-- Las tomas de la cola que no terminaron el issue.
SELECT issue_id, agent, outcome, relay FROM issue_queue_attempts
WHERE project_id = sqlc.arg(project_id) AND issue_id = ANY(sqlc.arg(issue_ids)::uuid[])
ORDER BY id
LIMIT sqlc.arg(max_rows)::int;

-- name: CostDone :many
-- Las que lo terminaron: se cerró mientras alguien lo tenía.
SELECT issue_id, holder, added_at FROM issue_queue_done
WHERE project_id = sqlc.arg(project_id) AND issue_id = ANY(sqlc.arg(issue_ids)::uuid[])
ORDER BY id
LIMIT sqlc.arg(max_rows)::int;

-- name: CostQueued :many
-- Lo que sigue en la cola.
SELECT issue_id, holder, added_at FROM issue_queue
WHERE project_id = sqlc.arg(project_id) AND issue_id = ANY(sqlc.arg(issue_ids)::uuid[]);

-- name: CostLinks :many
-- Todos los enlaces de los cambios que nombran alguno de esos issues, también los que van a otros: para saber cuáles se comparten.
SELECT l.project_id, l.tx, l.issue_project_id, l.issue_number, l.rel, l.not_closed, COALESCE(t.task, '')::text AS task, t.landed_at,
    EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = l.project_id AND r.kind = 'revert' AND r.of_tx = l.tx)::boolean AS reverted
FROM issue_land_links l
LEFT JOIN trunk_index t ON t.project_id = l.project_id AND t.tx = l.tx
WHERE (l.project_id, l.tx) IN (SELECT m.project_id, m.tx FROM issue_land_links m
    WHERE m.issue_project_id = sqlc.arg(project_id)::uuid AND m.issue_number = ANY(sqlc.arg(numbers)::int[]))
ORDER BY l.project_id, l.tx, l.issue_number
LIMIT sqlc.arg(max_rows)::int;

-- name: CostSpend :many
-- Los tokens declarados con el @N de esos cambios, de cualquier fecha.
SELECT COALESCE(change_tx, 0)::bigint AS change_tx,
    sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens)::bigint AS tokens
FROM agent_token_usage
WHERE project_id = sqlc.arg(project_id) AND change_tx = ANY(sqlc.arg(txs)::bigint[])
GROUP BY change_tx;

-- name: CostSpentLinks :many
-- Lo declarado en un periodo para cada @N, con los issues de este proyecto que ese cambio enlaza; lo más gastado primero.
WITH gasto AS (
    SELECT u.change_tx AS tx, sum(u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens)::bigint AS tokens
    FROM agent_token_usage u
    WHERE u.project_id = sqlc.arg(project_id)::uuid AND u.day >= sqlc.arg(since)::date AND u.day <= sqlc.arg(until)::date
      AND u.change_tx IS NOT NULL
    GROUP BY u.change_tx
)
SELECT l.issue_number, l.tx, l.rel, l.not_closed, COALESCE(t.task, '')::text AS task, g.tokens::bigint AS tokens,
    EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = l.project_id AND r.kind = 'revert' AND r.of_tx = l.tx)::boolean AS reverted
FROM gasto g
JOIN issue_land_links l ON l.project_id = sqlc.arg(project_id)::uuid AND l.tx = g.tx AND l.issue_project_id = sqlc.arg(project_id)::uuid
LEFT JOIN trunk_index t ON t.project_id = l.project_id AND t.tx = l.tx
ORDER BY g.tokens DESC, l.tx DESC, l.issue_number
LIMIT sqlc.arg(max_rows)::int;
