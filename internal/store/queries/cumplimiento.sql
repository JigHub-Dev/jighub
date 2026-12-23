-- Aplicaciones instaladas en la organización, con lo que pueden (resumen de cumplimiento).
-- name: ListComplianceApps :many
SELECT a.name, i.scopes, i.project_ids
FROM app_installations i JOIN oauth_apps a ON a.id = i.app_id
WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.removed_at IS NULL
ORDER BY a.name, i.app_id;
