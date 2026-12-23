-- Estimaciones de issues (internal/issues/estimaciones.go). La escala es del proyecto; sin fila, no se estima.

-- name: GetEstimateScale :one
SELECT scale FROM project_estimates WHERE project_id = $1;

-- name: ListEstimateScales :many
SELECT project_id, scale FROM project_estimates WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]);

-- name: UpsertEstimateScale :exec
INSERT INTO project_estimates (project_id, scale) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET scale = EXCLUDED.scale;

-- name: DeleteEstimateScale :exec
DELETE FROM project_estimates WHERE project_id = $1;

-- name: SetIssueEstimate :execrows
UPDATE issues SET estimate = sqlc.narg(estimate)::integer, updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number);

-- Al transferir un issue: el nuevo se lleva la estimación y el de origen la pierde, para no contarla dos veces.
-- name: CopyIssueEstimate :exec
UPDATE issues SET estimate = (SELECT s.estimate FROM issues s WHERE s.id = sqlc.arg(from_id))
WHERE issues.id = sqlc.arg(to_id);

-- name: ClearIssueEstimate :exec
UPDATE issues SET estimate = NULL WHERE id = $1;
