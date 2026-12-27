-- Los cambios de un pedido (internal/issues/pedido_cambios.go). Quién puede ver cada cosa lo decide quien llama.

-- name: PedidoLinks :many
-- Todos los enlaces de los cambios que nombran alguno de esos issues, también los que van a otros: para saber cuáles se
-- comparten. Lo más antiguo primero.
SELECT l.project_id, l.tx, l.issue_project_id, l.issue_number, l.rel, l.not_closed, l.state, lp.slug, lp.jigd_project,
    COALESCE(t.agent, '')::text AS agent, COALESCE(t.human, '')::text AS human, COALESCE(t.motive, '')::text AS motive,
    COALESCE(t.task, '')::text AS task, t.landed_at, (t.declared_at IS NOT NULL)::boolean AS declared
FROM issue_land_links l
JOIN projects lp ON lp.id = l.project_id
LEFT JOIN trunk_index t ON t.project_id = l.project_id AND t.tx = l.tx
WHERE (l.project_id, l.tx) IN (SELECT m.project_id, m.tx FROM issue_land_links m
    JOIN issues i ON i.project_id = m.issue_project_id AND i.number = m.issue_number
    WHERE i.id = ANY(sqlc.arg(issue_ids)::uuid[]))
ORDER BY t.landed_at NULLS FIRST, l.project_id, l.tx, l.issue_project_id, l.issue_number
LIMIT sqlc.arg(max_rows)::int;
