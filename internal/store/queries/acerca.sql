-- name: AcercaResumen :one
-- Lo que el panel «Acerca de» cuenta del tronco hasta @tx: cuántos cambios, cuál fue el primero y el último, y sus fechas.
SELECT count(*)::bigint AS cambios, coalesce(min(tx), 0)::bigint AS primero, coalesce(max(tx), 0)::bigint AS ultimo,
       min(landed_at)::timestamptz AS desde, max(landed_at)::timestamptz AS hasta
FROM trunk_index WHERE project_id = $1 AND tx <= $2;

-- name: AcercaAgentes :many
-- Agentes que más cambios entraron hasta @tx, con su último @N. Lo unido desde una propuesta cuenta a quien la propuso
-- (autoria.AgenteSQL).
SELECT s.agent, count(*)::bigint AS cambios, max(s.tx)::bigint AS ultimo
FROM (SELECT t.tx, (COALESCE((SELECT fp.author_name FROM proposals fp WHERE fp.project_id = t.project_id AND fp.merged_tx = t.tx
    AND fp.state = 'merged' AND t.declared_at IS NULL ORDER BY fp.number LIMIT 1), t.agent))::text AS agent
      FROM trunk_index t WHERE t.project_id = $1 AND t.tx <= $2) s
GROUP BY s.agent ORDER BY count(*) DESC, max(s.tx) DESC, s.agent LIMIT $3;

-- name: AcercaContarAgentes :one
SELECT count(DISTINCT (COALESCE((SELECT fp.author_name FROM proposals fp WHERE fp.project_id = t.project_id AND fp.merged_tx = t.tx
    AND fp.state = 'merged' AND t.declared_at IS NULL ORDER BY fp.number LIMIT 1), t.agent))::text)::bigint
FROM trunk_index t WHERE t.project_id = $1 AND t.tx <= $2;
