-- De qué pedido es cada cosa, para muchas a la vez (internal/issues/pedido_de.go). Quién puede ver qué lo decide quien llama.

-- name: LinksOfChanges :many
-- Los enlaces de esos @N con la tarea de jig de cada cambio. Devuelve el producto de proyectos por @N: quien llama toma los
-- pares que pidió.
SELECT l.project_id, l.tx, l.issue_project_id, l.issue_number, l.rel, l.not_closed, COALESCE(t.task, '')::text AS task
FROM issue_land_links l
LEFT JOIN trunk_index t ON t.project_id = l.project_id AND t.tx = l.tx
WHERE l.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND l.tx = ANY(sqlc.arg(txs)::bigint[])
ORDER BY l.project_id, l.tx, l.issue_project_id, l.issue_number;

-- name: RequestRoots :many
-- El issue de arriba del árbol de cada uno, subiendo también a otro proyecto si está entre los `readable`. Un issue sin padre
-- ni partes a la vista, ni prueba ni archivos dejados en él, no sale. Devuelve el producto de proyectos por números.
WITH RECURSIVE up AS (
    SELECT i.project_id, i.number, i.id AS node, 0 AS depth FROM issues i
    WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND i.number = ANY(sqlc.arg(numbers)::int[])
    UNION ALL
    SELECT u.project_id, u.number, x.parent_id, u.depth + 1 FROM up u
    JOIN (SELECT ip.child_id, ip.parent_id FROM issue_parents ip
          UNION ALL SELECT cl.to_id, cl.from_id FROM issue_cross_links cl WHERE cl.kind = 'parent') x ON x.child_id = u.node
    JOIN issues pi ON pi.id = x.parent_id AND pi.project_id = ANY(sqlc.arg(readable)::uuid[])
    WHERE u.depth < sqlc.arg(max_depth)::int
)
SELECT DISTINCT ON (u.project_id, u.number) u.project_id, u.number, r.project_id AS root_project_id, r.number AS root_number, r.title AS root_title
FROM up u JOIN issues r ON r.id = u.node
WHERE u.depth > 0 OR EXISTS (SELECT 1 FROM issue_parents c WHERE c.parent_id = u.node)
    OR EXISTS (SELECT 1 FROM issue_cross_links k JOIN issues ki ON ki.id = k.to_id
        WHERE k.kind = 'parent' AND k.from_id = u.node AND ki.project_id = ANY(sqlc.arg(readable)::uuid[]))
    OR EXISTS (SELECT 1 FROM request_proofs rp WHERE rp.project_id = u.project_id AND rp.issue_number = u.number AND rp.removed_at IS NULL)
    OR EXISTS (SELECT 1 FROM request_files rf WHERE rf.project_id = u.project_id AND rf.issue_number = u.number AND rf.removed_at IS NULL)
ORDER BY u.project_id, u.number, u.depth DESC;

-- name: LandsOfAuthorsIn :many
-- De los últimos cambios de cada proyecto, los de quienes entraron alguno de esos @N: la misma persona y la misma sesión de
-- agente (issues.agentRoot). Un grupo sale siempre entero, y quien llama toma el de cada @N preguntado.
WITH w AS MATERIALIZED (
    SELECT x.project_id, x.tx, x.agent, x.human, x.motive, x.task, x.landed_at, x.declared, COALESCE(x.human, '') AS who,
        split_part(CASE WHEN x.human <> '' AND starts_with(x.agent, x.human || '/') THEN substr(x.agent, length(x.human) + 2)
            ELSE x.agent END, '/', 1) AS root
    FROM projects p
    CROSS JOIN LATERAL (SELECT t.project_id, t.tx, t.agent, t.human, t.motive, t.task, t.landed_at, (t.declared_at IS NOT NULL)::bool AS declared
        FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' ORDER BY t.tx DESC LIMIT sqlc.arg(max_rows)::int) x
    WHERE p.id = ANY(sqlc.arg(project_ids)::uuid[])
), asked AS MATERIALIZED (
    SELECT DISTINCT project_id, who, root FROM w WHERE tx = ANY(sqlc.arg(txs)::bigint[])
)
SELECT w.project_id, w.tx, w.agent, w.human, w.motive, w.task, w.landed_at, w.declared
FROM w JOIN asked a ON a.project_id = w.project_id AND a.who = w.who AND a.root = w.root
ORDER BY w.project_id, w.tx;
