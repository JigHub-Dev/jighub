-- Ejecuciones por organización y mes (internal/quota) y las excepciones de toda la instalación.

-- name: AddOrgMonthRun :one
-- Suma una y devuelve cuántas van. El bloqueo de la fila serializa las altas de una misma organización hasta que termina la
-- transacción: si se deshace, lo sumado se deshace con ella.
INSERT INTO org_usage_months (org_id, month, runs) VALUES (sqlc.arg(org_id), sqlc.arg(month), 1)
ON CONFLICT (org_id, month) DO UPDATE SET runs = org_usage_months.runs + 1
RETURNING runs;

-- name: GetOrgMonthRuns :one
SELECT COALESCE((SELECT runs FROM org_usage_months WHERE org_id = sqlc.arg(org_id) AND month = sqlc.arg(month)), 0)::int AS runs;

-- name: ListAllQuotaOverrides :many
-- Las excepciones de todas las organizaciones, para quien opera la instalación (contexto de mantenimiento).
SELECT o.slug AS org_slug, q.resource, q.limit_value, q.note, q.updated_at
FROM org_quota_overrides q JOIN organizations o ON o.id = q.org_id
ORDER BY o.slug, q.resource;
