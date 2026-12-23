-- Identidad de CI: políticas de confianza y `jti` ya usados (internal/citrust, internal/accounts/ci.go, internal/tokens/ci.go).

-- name: CreateTrustPolicy :one
INSERT INTO trust_policies (org_id, project_id, name, issuer, audience, conditions, agent_id, permissions, ttl_seconds, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: GetTrustPolicy :one
SELECT * FROM trust_policies WHERE id = $1 AND org_id = $2;

-- name: CountTrustPolicies :one
SELECT count(*)::int FROM trust_policies WHERE org_id = $1;

-- Todas las de la organización (las de proyecto y las de toda la organización), con el nombre del agente y del proyecto.
-- name: ListTrustPoliciesOfOrg :many
SELECT p.*, a.handle AS agent_handle, coalesce(pr.slug, '')::text AS project_slug, coalesce(pr.name, '')::text AS project_name
FROM trust_policies p
JOIN users a ON a.id = p.agent_id
LEFT JOIN projects pr ON pr.id = p.project_id
WHERE p.org_id = $1
ORDER BY p.created_at DESC, p.id
LIMIT 100;

-- Las de un proyecto y las de toda la organización, que también lo cubren.
-- name: ListTrustPoliciesOfProject :many
SELECT p.*, a.handle AS agent_handle, coalesce(pr.slug, '')::text AS project_slug, coalesce(pr.name, '')::text AS project_name
FROM trust_policies p
JOIN users a ON a.id = p.agent_id
LEFT JOIN projects pr ON pr.id = p.project_id
WHERE p.org_id = $1 AND (p.project_id = $2 OR p.project_id IS NULL)
ORDER BY p.project_id IS NULL, p.created_at DESC, p.id
LIMIT 100;

-- Lo que mira el intercambio: las vigentes de un emisor en lo que la petición nombra, la organización y, si la da, el
-- proyecto. Las de otra organización o de otro proyecto no pueden tapar ni volver ambiguas las propias (una organización tiene
-- como mucho 100). Corre en mantenimiento (todavía no hay organización fijada).
-- name: ListCIPoliciesForExchange :many
SELECT p.* FROM trust_policies p JOIN organizations o ON o.id = p.org_id
WHERE o.slug = sqlc.arg(org_slug) AND p.issuer = sqlc.arg(issuer) AND p.enabled AND p.expires_at > now() AND p.created_by IS NOT NULL
  AND (p.project_id IS NULL OR p.project_id IN (SELECT pr.id FROM projects pr WHERE pr.org_id = o.id AND jighub_clave(pr.slug) = jighub_clave(sqlc.arg(project_slug)::text)))
ORDER BY p.created_at, p.id;

-- Las audiencias de la organización nombrada para ese emisor, vigentes o no: con ellas se sabe si un rechazo es suyo (y lo ve en
-- su auditoría) o si alguien solo escribió su nombre.
-- name: CIIssuerAudiences :many
SELECT DISTINCT p.org_id, p.audience FROM trust_policies p JOIN organizations o ON o.id = p.org_id
WHERE o.slug = sqlc.arg(org_slug) AND p.issuer = sqlc.arg(issuer);

-- name: SetTrustPolicyEnabled :execrows
UPDATE trust_policies SET enabled = $3, updated_at = now() WHERE id = $1 AND org_id = $2;

-- Confirmar (o renovar): quien lo hace pasa a responder por la política y empieza otro plazo. Una pausada sigue pausada. Quien
-- fijó las condiciones sigue constando como respaldo (disparador trust_policies_condiciones).
-- name: ConfirmTrustPolicy :execrows
UPDATE trust_policies SET created_by = sqlc.arg(created_by), expires_at = now() + interval '90 days', updated_at = now()
WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id);

-- name: DeleteTrustPolicy :execrows
DELETE FROM trust_policies WHERE id = $1 AND org_id = $2;

-- Anota el último uso como mucho una vez por minuto.
-- name: TouchTrustPolicy :exec
UPDATE trust_policies SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- Un `jti` solo se cambia una vez: 0 filas insertadas es un replay (la clave primaria decide, también entre réplicas).
-- name: UseTrustJTI :execrows
INSERT INTO trust_token_uses (issuer, jti, org_id, policy_id, expires_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (issuer, jti) DO NOTHING;

-- name: PurgeTrustJTIs :execrows
DELETE FROM trust_token_uses WHERE expires_at < now() - interval '1 hour';

-- Los eventos recientes de identidad de CI de la organización; con ids, solo los de esas políticas.
-- name: ListCIEvents :many
SELECT a.at, a.action, a.result, a.resource_kind, a.resource_id, a.ip, a.detail
FROM audit_events a
WHERE a.org_id = @org_id::uuid AND a.action LIKE 'ci.%' AND a.at > now() - interval '30 days'
  AND (sqlc.narg(ids)::text[] IS NULL OR a.resource_id = ANY(sqlc.narg(ids)::text[]))
ORDER BY a.at DESC, a.id DESC LIMIT @lim::int;

-- Las vigentes que alguien responde, de una organización o de todas (barrido): se repasa si su creadora todavía puede.
-- name: ListCurrentTrustPolicies :many
SELECT * FROM trust_policies WHERE expires_at > now() AND created_by IS NOT NULL
  AND (sqlc.narg(org_id)::uuid IS NULL OR org_id = sqlc.narg(org_id)::uuid);

-- Caduca solo si sigue respondiendo la misma persona: una confirmación de otra entretanto no se pisa.
-- name: ExpireTrustPolicy :execrows
UPDATE trust_policies SET expires_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND created_by = sqlc.arg(created_by)::uuid AND expires_at > now();

-- La política de un token que ya se entregó, si hoy sigue valiendo (tokens/ci_paquetes.go).
-- name: GetTrustPolicyForToken :one
SELECT * FROM trust_policies WHERE id = $1 AND enabled AND expires_at > now() AND created_by IS NOT NULL;
