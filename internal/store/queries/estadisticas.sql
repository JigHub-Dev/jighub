-- Estadísticas del proyecto: consultas pesadas sobre el índice del tronco. Los días se cuentan en UTC.

-- name: StatsFirstTrunk :one
SELECT min(landed_at)::timestamptz AS first_at FROM trunk_index WHERE project_id = $1;

-- name: StatsLandsPorDia :many
SELECT (landed_at AT TIME ZONE 'UTC')::date AS dia,
       count(*)::int AS lands
FROM trunk_index
WHERE project_id = $1 AND landed_at >= $2 AND kind = 'land'
GROUP BY 1
ORDER BY 1;

