-- Permisos máximos de los agentes en una organización (internal/authz/tope_agentes.go).

-- name: GetOrgAgentCeiling :one
SELECT max_role FROM org_agent_ceiling WHERE org_id = $1;

-- name: SetOrgAgentCeiling :execrows
INSERT INTO org_agent_ceiling (org_id, max_role, updated_by)
VALUES (sqlc.arg(org_id), sqlc.arg(max_role), sqlc.arg(updated_by)::uuid)
ON CONFLICT (org_id) DO UPDATE SET max_role = EXCLUDED.max_role, updated_by = EXCLUDED.updated_by, updated_at = now()
    WHERE org_agent_ceiling.max_role <> EXCLUDED.max_role;

-- name: DropOrgAgentCeiling :execrows
DELETE FROM org_agent_ceiling WHERE org_id = $1;
