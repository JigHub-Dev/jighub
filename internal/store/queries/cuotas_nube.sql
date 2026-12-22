-- Uso que solo se mide para mostrar las cuotas (internal/quota).

-- name: OrgOldestAudit :one
SELECT at FROM audit_events WHERE org_id = sqlc.arg(org_id)::uuid ORDER BY at LIMIT 1;
