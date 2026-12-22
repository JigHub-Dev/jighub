-- name: AcercaResumen :one
-- Lo que el panel «Acerca de» cuenta del tronco hasta @tx: cuántos cambios, cuál fue el primero y el último, y sus fechas.
SELECT count(*)::bigint AS cambios, coalesce(min(tx), 0)::bigint AS primero, coalesce(max(tx), 0)::bigint AS ultimo,
       min(landed_at)::timestamptz AS desde, max(landed_at)::timestamptz AS hasta
FROM trunk_index WHERE project_id = $1 AND tx <= $2;

-- name: AcercaAgentes :many
-- Agentes que más cambios entraron hasta @tx, con su último @N.
SELECT agent, count(*)::bigint AS cambios, max(tx)::bigint AS ultimo
FROM trunk_index WHERE project_id = $1 AND tx <= $2
GROUP BY agent ORDER BY count(*) DESC, max(tx) DESC, agent LIMIT $3;

-- name: AcercaContarAgentes :one
SELECT count(DISTINCT agent)::bigint FROM trunk_index WHERE project_id = $1 AND tx <= $2;
