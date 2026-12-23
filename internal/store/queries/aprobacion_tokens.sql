-- Aprobación de tokens por quien es dueño (internal/tokens/aprobacion.go). Qué espera aprobación lo dice la función
-- jighub_token_sin_aprobar.

-- name: GetTokenApprovalSince :one
SELECT since FROM org_token_approval_policy WHERE org_id = $1;

-- Encendida otra vez sin haberla apagado, la fecha no cambia.
-- name: RequireTokenApproval :execrows
INSERT INTO org_token_approval_policy (org_id, set_by) VALUES (sqlc.arg(org_id), sqlc.arg(set_by)::uuid)
ON CONFLICT (org_id) DO NOTHING;

-- name: DropTokenApproval :execrows
DELETE FROM org_token_approval_policy WHERE org_id = $1;

-- name: ApproveOrgToken :exec
INSERT INTO org_token_approvals (token_id, org_id, approved_by)
VALUES (sqlc.arg(token_id), sqlc.arg(org_id), sqlc.arg(approved_by)::uuid)
ON CONFLICT (token_id, org_id) DO NOTHING;

-- Una autorización de aplicación o una sesión de jig o jh.
-- name: ApproveOrgGrant :exec
INSERT INTO oauth_grant_org_approvals (grant_id, org_id, approved_by)
VALUES (sqlc.arg(grant_id), sqlc.arg(org_id), sqlc.arg(approved_by)::uuid)
ON CONFLICT (grant_id, org_id) DO NOTHING;

-- Una política de identidad de CI.
-- name: ApproveOrgPolicy :exec
INSERT INTO trust_policy_org_approvals (policy_id, org_id, approved_by)
VALUES (sqlc.arg(policy_id), sqlc.arg(org_id), sqlc.arg(approved_by)::uuid)
ON CONFLICT (policy_id, org_id) DO NOTHING;

-- Al nacer un acceso que espera aprobación, se avisa a cada dueño de la organización que la exige y a la que alcanza.
-- name: MailOwnersTokenPending :exec
INSERT INTO security_mails (user_id, address, subject, body, href)
SELECT u.id, u.email, 'un acceso espera tu aprobación en ' || o.slug,
    'La cuenta @' || h.handle || ' tiene ' || CASE t.kind WHEN 'token' THEN 'un token nuevo' WHEN 'ci' THEN 'una política de CI nueva o confirmada' ELSE 'una sesión o autorización nueva' END
    || ' que alcanza la organización ' || o.slug || '. No entra en ella hasta que la apruebes.',
    '/orgs/' || o.slug || '/accesos/tokens'
  FROM org_token_approval_policy p
  JOIN organizations o ON o.id = p.org_id
  JOIN org_members e ON e.org_id = o.id AND e.role = 'owner' AND NOT e.unaccepted
  JOIN users u ON u.id = e.user_id
  JOIN agent_credentials t ON t.id = sqlc.arg(token_id)::uuid
  JOIN users h ON h.id = t.user_id
 WHERE jighub_token_sin_aprobar(t.id, p.org_id)
   AND ((t.project_ids IS NULL AND t.org_ids IS NULL) OR p.org_id = ANY(t.org_ids)
        OR EXISTS (SELECT 1 FROM projects j WHERE j.org_id = p.org_id AND j.id = ANY(t.project_ids)))
   AND u.email IS NOT NULL AND u.email <> '' AND u.deleted_at IS NULL AND u.disabled_at IS NULL;

-- Y a quien lo emitió o aprobó, para que no crea que falla.
-- name: MailIssuerTokenPending :exec
INSERT INTO security_mails (user_id, address, subject, body, href)
SELECT u.id, u.email, 'tu acceso espera aprobación en ' || o.slug,
    CASE t.kind WHEN 'token' THEN 'El token' WHEN 'ci' THEN 'La política de CI' ELSE 'La sesión o autorización' END
    || ' «' || t.name || '» no entra en la organización ' || o.slug || ' hasta que lo apruebe quien es dueño. En lo demás ya sirve.',
    CASE t.kind WHEN 'token' THEN '/ajustes/tokens' ELSE '/ajustes/seguridad' END
  FROM org_token_approval_policy p
  JOIN organizations o ON o.id = p.org_id
  JOIN agent_credentials t ON t.id = sqlc.arg(token_id)::uuid
  JOIN users u ON u.id = coalesce(t.issuer, t.user_id)
 WHERE jighub_token_sin_aprobar(t.id, p.org_id)
   AND ((t.project_ids IS NULL AND t.org_ids IS NULL) OR p.org_id = ANY(t.org_ids)
        OR EXISTS (SELECT 1 FROM projects j WHERE j.org_id = p.org_id AND j.id = ANY(t.project_ids)))
   AND u.email IS NOT NULL AND u.email <> '' AND u.deleted_at IS NULL AND u.disabled_at IS NULL;

-- name: MailTokenApproved :exec
INSERT INTO security_mails (user_id, address, subject, body, href)
SELECT u.id, u.email, 'tu acceso ya entra en ' || o.slug,
    'Quien es dueño de la organización ' || o.slug || ' aprobó «' || t.name || '».',
    CASE t.kind WHEN 'token' THEN '/ajustes/tokens' ELSE '/ajustes/seguridad' END
  FROM agent_credentials t JOIN users u ON u.id = coalesce(t.issuer, t.user_id) JOIN organizations o ON o.id = sqlc.arg(org_id)::uuid
 WHERE t.id = sqlc.arg(token_id)::uuid AND u.email IS NOT NULL AND u.email <> '' AND u.deleted_at IS NULL AND u.disabled_at IS NULL
   AND u.id <> sqlc.arg(approved_by)::uuid;
