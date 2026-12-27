-- La lectura de un pedido (internal/issues/pedido.go): un pedido es un issue con sus sub-issues. Quién puede ver cada cosa lo
-- decide quien llama: aquí solo entran los issues que ya pasaron ese filtro.

-- name: PedidoIssues :many
-- Lo que falta saber de cada tarea. blockers: los issues abiertos que la bloquean, también de otro proyecto si está entre los
-- `readable`. queued: está en la cola de los agentes.
SELECT i.id, i.status, i.updated_at, i.closed_at,
    EXISTS (SELECT 1 FROM issue_queue cq WHERE cq.issue_id = i.id)::boolean AS queued,
    ARRAY(SELECT x.blocker_id FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id
            WHERE x.blocked_id = i.id AND b.state = 'open'
        UNION SELECT c.from_id FROM issue_cross_links c JOIN issues b ON b.id = c.from_id
            WHERE c.kind = 'blocks' AND c.to_id = i.id AND b.state = 'open' AND b.project_id = ANY(sqlc.arg(readable)::uuid[]))::uuid[] AS blockers
FROM issues i WHERE i.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: SeenChanges :many
-- Los @N que esa persona dio por vistos entre los que se preguntan.
SELECT project_id, tx FROM change_seen
WHERE user_id = sqlc.arg(user_id) AND project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND tx = ANY(sqlc.arg(txs)::bigint[]);

-- name: MarkChangesSeen :exec
INSERT INTO change_seen (user_id, project_id, tx)
SELECT sqlc.arg(user_id)::uuid, sqlc.arg(project_id)::uuid, t.tx FROM unnest(sqlc.arg(txs)::bigint[]) AS t (tx)
ON CONFLICT DO NOTHING;

-- name: AutoRequestLands :many
-- Los últimos cambios del tronco, para agrupar los pedidos automáticos (internal/issues/pedido_auto.go).
SELECT tx, agent, human, motive, task, landed_at, (declared_at IS NOT NULL)::bool AS declared FROM trunk_index
WHERE project_id = sqlc.arg(project_id) AND kind = 'land' ORDER BY tx DESC LIMIT sqlc.arg(max_rows);
