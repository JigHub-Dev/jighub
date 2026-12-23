-- Cuánto y cómo se despliega en un entorno (internal/deployments/metricas.go).

-- name: DeploymentCounts :one
SELECT count(*) FILTER (WHERE state = 'correcto')::bigint AS ok,
    count(*) FILTER (WHERE state = 'fallido')::bigint AS failed,
    count(*) FILTER (WHERE state = 'correcto' AND rollback)::bigint AS rollbacks
FROM deployments
WHERE project_id = sqlc.arg(project_id)::uuid AND environment_id = sqlc.arg(environment_id)::uuid AND finished_at >= sqlc.arg(since)::timestamptz;

-- La mediana de lo que tardó cada cambio desde que entró en el tronco hasta llegar al entorno. Cada cambio cuenta una vez: la
-- primera que un despliegue lo pasa (prev es lo más alto que hubo antes). El primer despliegue del entorno no cuenta.
-- name: DeploymentLeadTime :one
WITH ok AS (
    SELECT d.tx, d.finished_at, d.rollback,
        max(d.tx) OVER (ORDER BY d.finished_at, d.id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev
    FROM deployments d
    WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.environment_id = sqlc.arg(environment_id)::uuid AND d.state = 'correcto'
)
SELECT count(*)::bigint AS changes,
    COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM ok.finished_at - t.landed_at)), 0)::float8 AS median_seconds
FROM ok
JOIN trunk_index t ON t.project_id = sqlc.arg(project_id)::uuid AND t.tx > ok.prev AND t.tx <= ok.tx AND t.kind = 'land'
WHERE NOT ok.rollback AND ok.finished_at >= sqlc.arg(since)::timestamptz;
