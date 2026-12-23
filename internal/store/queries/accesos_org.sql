-- Los accesos que alcanzan una organización, de personas y de agentes (internal/tokens/accesos_org.go).

-- Tokens, sesiones y políticas de CI vivos de quien es de la organización o tiene un rol en ella y cuyo alcance la incluye, sin
-- lo que ya se le quitó. De los proyectos de la lista solo salen los de esta organización.
-- name: ListOrgReachingAccess :many
SELECT v.id::uuid AS id, v.kind::text AS kind, v.name::text AS name, v.user_id::uuid AS user_id, u.handle, u.display_name,
       (u.kind = 'agent')::boolean AS agente, coalesce(u.responsible_org_id = sqlc.arg(org_id)::uuid, false)::boolean AS propio,
       v.created_at::timestamptz AS created_at, v.last_used_at::timestamptz AS last_used_at, t.expires_at::timestamptz AS expires_at,
       coalesce(t.permissions, '{}')::text[] AS permisos,
       (v.project_ids IS NULL AND v.org_ids IS NULL)::boolean AS sin_lista,
       jighub_token_sin_aprobar(v.id, sqlc.arg(org_id)::uuid)::boolean AS pendiente,
       ARRAY(SELECT p.slug FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid AND p.id = ANY(v.project_ids) ORDER BY p.slug)::text[] AS proyectos
  FROM agent_credentials v
  JOIN users u ON u.id = v.user_id
  LEFT JOIN api_tokens t ON v.kind = 'token' AND t.id = v.id
 WHERE v.live AND u.disabled_at IS NULL AND u.deleted_at IS NULL
   AND (NOT sqlc.arg(only_pending)::boolean OR jighub_token_sin_aprobar(v.id, sqlc.arg(org_id)::uuid))
   AND (sqlc.narg('only')::uuid IS NULL OR v.id = sqlc.narg('only')::uuid)
   AND (sqlc.narg(agents)::boolean IS NULL OR (u.kind = 'agent') = sqlc.narg(agents)::boolean)
   AND (sqlc.narg(handle)::text IS NULL OR u.handle = sqlc.narg(handle)::text)
   AND (coalesce(u.responsible_org_id = sqlc.arg(org_id)::uuid, false)
        OR EXISTS (SELECT 1 FROM org_members e WHERE e.user_id = u.id AND e.org_id = sqlc.arg(org_id)::uuid AND NOT e.unaccepted)
        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = u.id))
   AND ((v.project_ids IS NULL AND v.org_ids IS NULL) OR sqlc.arg(org_id)::uuid = ANY(v.org_ids)
        OR EXISTS (SELECT 1 FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid AND p.id = ANY(v.project_ids)))
   AND NOT EXISTS (SELECT 1 FROM api_token_org_cuts x WHERE x.token_id = v.id AND x.org_id = sqlc.arg(org_id)::uuid)
   AND NOT EXISTS (SELECT 1 FROM oauth_grant_org_cuts x WHERE x.grant_id = v.id AND x.org_id = sqlc.arg(org_id)::uuid)
   AND NOT EXISTS (SELECT 1 FROM trust_policy_org_cuts x WHERE x.policy_id = v.id AND x.org_id = sqlc.arg(org_id)::uuid)
 ORDER BY u.handle, v.created_at, v.id
 LIMIT sqlc.arg(tope);

-- Aviso por correo a quien emitió o aprobó un acceso que un dueño quitó a mano.
-- name: MailOrgAccessRemoved :exec
INSERT INTO security_mails (user_id, address, subject, body, href)
SELECT u.id, u.email, 'un acceso tuyo dejó de entrar en ' || o.slug,
    'Quien es dueño de la organización ' || o.slug || ' quitó el acceso a ella a: ' || t.name
    || '. En las demás organizaciones sigue igual. Para volver a entrar, crea otro token o aprueba otra vez la sesión.',
    '/ajustes/seguridad'
FROM agent_credentials t JOIN users u ON u.id = t.issuer JOIN organizations o ON o.id = sqlc.arg(org_id)::uuid
WHERE t.id = sqlc.arg(id)::uuid AND u.email IS NOT NULL AND u.email <> '' AND u.deleted_at IS NULL AND u.disabled_at IS NULL
    AND u.id <> sqlc.arg(cut_by)::uuid;
