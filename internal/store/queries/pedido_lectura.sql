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

-- name: AutoRequestLandsOf :many
-- AutoRequestLands de varios proyectos a la vez: los últimos de cada uno. Devuelve motivo y tarea: se lee por internal/tapado.
SELECT p.id AS project_id, t.tx, t.agent, t.human, t.motive, t.task, t.landed_at, t.declared
FROM projects p CROSS JOIN LATERAL (
    SELECT x.tx, x.agent, x.human, x.motive, x.task, x.landed_at, (x.declared_at IS NOT NULL)::bool AS declared
    FROM trunk_index x WHERE x.project_id = p.id AND x.kind = 'land' ORDER BY x.tx DESC LIMIT sqlc.arg(max_rows)
) t
WHERE p.id = ANY(sqlc.arg(project_ids)::uuid[])
ORDER BY p.id, t.tx DESC;

-- name: AutoRequestLands :many
-- Los últimos cambios del tronco, para agrupar los pedidos automáticos (internal/issues/pedido_auto.go).
SELECT tx, agent, human, motive, task, landed_at, (declared_at IS NOT NULL)::bool AS declared FROM trunk_index
WHERE project_id = sqlc.arg(project_id) AND kind = 'land' ORDER BY tx DESC LIMIT sqlc.arg(max_rows);

-- name: PedidoPending :many
-- Lo que al pedido le queda por resolver, en una ida: los reparos abiertos de sus cambios (proposal 0) y las propuestas abiertas y
-- listas cuyo título o descripción nombran alguno de sus issues (tx 0). `mentions` solo descarta las que no nombran ningún número:
-- cuál dice arreglarlo, y qué par proyecto y @N se preguntaba, lo mira quien llama.
SELECT r.project_id, r.tx, 0::int AS proposal, ''::text AS title, ''::text AS body
FROM land_reviews r
WHERE r.project_id = ANY(sqlc.arg(change_projects)::uuid[]) AND r.tx = ANY(sqlc.arg(txs)::bigint[])
    AND r.state = 'concern' AND r.resolved_at IS NULL
UNION ALL
(SELECT p.project_id, 0::bigint, p.number, p.title, COALESCE(c.body, '')::text
FROM proposals p
LEFT JOIN conv_comments c ON c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
    AND c.role = 'description'
WHERE p.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND p.state = 'open' AND NOT p.draft
    AND (p.title ~ sqlc.arg(mentions)::text OR c.body ~ sqlc.arg(mentions)::text)
ORDER BY p.number DESC
LIMIT 100);
