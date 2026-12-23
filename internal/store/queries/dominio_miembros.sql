-- Regla «solo miembros con correo de un dominio verificado» (internal/accounts/dominio_miembros.go). La hace cumplir la
-- base (disparador jighub_dominio).

-- name: GetOrgMemberDomainOnly :one
SELECT coalesce((SELECT o.member_domain_only FROM org_rules o WHERE o.org_id = sqlc.arg(org_id)::uuid), false)::boolean AS activa;

-- name: SetOrgMemberDomainOnly :exec
INSERT INTO org_rules (org_id, member_domain_only, updated_by)
VALUES (sqlc.arg(org_id)::uuid, sqlc.arg(activa)::boolean, sqlc.arg(updated_by)::uuid)
ON CONFLICT (org_id) DO UPDATE SET member_domain_only = EXCLUDED.member_domain_only, updated_by = EXCLUDED.updated_by, updated_at = now();

-- Los miembros que hoy no podrían entrar. No salen quienes no aceptaron estar.
-- name: ListMembersOutsideDomain :many
SELECT u.handle FROM org_members m JOIN users u ON u.id = m.user_id
 WHERE m.org_id = sqlc.arg(org_id)::uuid AND u.disabled_at IS NULL AND NOT m.unaccepted
   AND NOT jighub_cumple_dominio(m.org_id, m.user_id)
 ORDER BY u.handle;
