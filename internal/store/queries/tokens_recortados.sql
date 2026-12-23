-- Tokens de agente que no cumplen SSO o dos pasos (internal/tokens/politica_org.go).

-- Los accesos vigentes de agentes de una organización (esta u otra) que no cumplen lo que esta exige: tokens, autorizaciones OAuth y
-- sesiones de jig. Qué es «no cumplir» lo dice la vista org_agent_access: emitido antes de encender la política o antes de que
-- el agente tuviera acceso aquí, o emitido por un miembro o colaborador externo que hoy no tiene dos pasos. Nada de lo que devuelve es de otra
-- organización.
-- name: ListOrgTokensNotComplying :many
SELECT v.id::uuid AS id, v.kind::text AS kind, v.name::text AS name, v.created_at::timestamptz AS created_at,
       v.last_used_at::timestamptz AS last_used_at, u.handle, u.display_name,
       (u.responsible_org_id = v.org_id)::boolean AS propio,
       v.antes_sso::boolean AS antes_sso, v.antes_dos_pasos::boolean AS antes_dos_pasos,
       v.emisor_sin_dos_pasos::boolean AS emisor_sin_dos_pasos,
       coalesce((SELECT p.handle FROM users p
                  WHERE p.id = v.issuer
                    AND (EXISTS (SELECT 1 FROM org_members e WHERE e.user_id = p.id AND e.org_id = v.org_id AND NOT e.unaccepted)
                         OR (EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = v.org_id AND r.user_id = p.id)
                             AND NOT EXISTS (SELECT 1 FROM org_members e WHERE e.user_id = p.id AND e.org_id = v.org_id)))), '')::text AS emisor
  FROM org_agent_access v JOIN users u ON u.id = v.user_id
 WHERE v.org_id = sqlc.arg(org_id)::uuid AND v.live AND (v.antes_sso OR v.antes_dos_pasos OR v.emisor_sin_dos_pasos)
   AND ((v.project_ids IS NULL AND v.org_ids IS NULL) OR v.org_id = ANY(v.org_ids)
        OR EXISTS (SELECT 1 FROM projects p WHERE p.org_id = v.org_id AND p.id = ANY(v.project_ids)))
   AND NOT EXISTS (SELECT 1 FROM api_token_org_cuts x WHERE x.token_id = v.id AND x.org_id = v.org_id)
   AND NOT EXISTS (SELECT 1 FROM oauth_grant_org_cuts x WHERE x.grant_id = v.id AND x.org_id = v.org_id)
   AND NOT EXISTS (SELECT 1 FROM trust_policy_org_cuts x WHERE x.policy_id = v.id AND x.org_id = v.org_id)
 ORDER BY u.handle, v.created_at, v.id;

-- name: MarkPolicyOrgCuts :exec
INSERT INTO trust_policy_org_cuts (policy_id, org_id, cut_by)
SELECT p.id, sqlc.arg(org_id)::uuid, sqlc.arg(cut_by)::uuid FROM trust_policies p WHERE p.id = ANY(sqlc.arg(ids)::uuid[])
ON CONFLICT (policy_id, org_id) DO NOTHING;

-- name: MarkGrantOrgCuts :exec
INSERT INTO oauth_grant_org_cuts (grant_id, org_id, cut_by)
SELECT g.id, sqlc.arg(org_id)::uuid, sqlc.arg(cut_by)::uuid FROM oauth_grants g WHERE g.id = ANY(sqlc.arg(ids)::uuid[])
ON CONFLICT (grant_id, org_id) DO NOTHING;

-- Marca el recorte en esos tokens y en los que salieron de ellos al rotar.
-- name: MarkTokenOrgCuts :exec
WITH RECURSIVE cadena AS (
    SELECT t.id FROM api_tokens t WHERE t.id = ANY(sqlc.arg(ids)::uuid[])
    UNION
    SELECT h.id FROM api_tokens h JOIN cadena c ON h.rotated_from = c.id
)
INSERT INTO api_token_org_cuts (token_id, org_id, cut_by)
SELECT id, sqlc.arg(org_id)::uuid, sqlc.arg(cut_by)::uuid FROM cadena
ON CONFLICT (token_id, org_id) DO NOTHING;

-- Aviso por correo a quien emitió o aprobó los accesos que se cortan, uno por persona y corte.
-- name: MailTokenOrgCuts :exec
INSERT INTO security_mails (user_id, address, subject, body, href)
SELECT u.id, u.email, 'un acceso de agente tuyo dejó de entrar en ' || o.slug,
    'La organización ' || o.slug || ' quitó el acceso a tokens o sesiones de agente que emitiste o aprobaste (' || string_agg(t.name, ', ' ORDER BY t.name)
    || ') porque no cumplían sus reglas de inicio de sesión. En las demás organizaciones siguen igual. Para volver a entrar, emite otro token o aprueba otra vez.',
    '/ajustes/seguridad'
FROM agent_credentials t JOIN users u ON u.id = t.issuer JOIN organizations o ON o.id = sqlc.arg(org_id)::uuid
WHERE t.id = ANY(sqlc.arg(ids)::uuid[]) AND u.email IS NOT NULL AND u.email <> '' AND u.deleted_at IS NULL AND u.disabled_at IS NULL
    AND u.id <> sqlc.arg(cut_by)::uuid
GROUP BY u.id, u.email, o.slug;

-- Como al retirar de la organización (CortarTokensEnOrg): quien lleva lista pierde de ella los proyectos de la organización y
-- se revoca solo si se queda sin ninguno. Sin lista no se toca: lo cierra la marca.
-- name: TrimTokensOutOfOrg :exec
WITH fuera AS (
    SELECT coalesce(array_agg(p.id), '{}'::uuid[]) AS ids FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid
), tocados AS (
    SELECT t.id, ARRAY(SELECT l.id FROM unnest(t.project_ids) AS l(id) WHERE l.id <> ALL (f.ids))::uuid[] AS quedan
      FROM api_tokens t, fuera f
     WHERE t.revoked_at IS NULL AND t.project_ids && f.ids
       AND EXISTS (SELECT 1 FROM api_token_org_cuts x WHERE x.token_id = t.id AND x.org_id = sqlc.arg(org_id)::uuid)
     ORDER BY t.id
     FOR NO KEY UPDATE OF t
)
UPDATE api_tokens t SET
    project_ids = CASE WHEN cardinality(x.quedan) = 0 THEN t.project_ids ELSE x.quedan END,
    revoked_at = CASE WHEN cardinality(x.quedan) = 0 THEN now() END,
    revoked_by = CASE WHEN cardinality(x.quedan) = 0 THEN sqlc.arg(revoker)::uuid END
FROM tocados x WHERE t.id = x.id;

-- ¿Está cerrado este acceso en la organización? Porque su dueño lo quitó, porque espera su aprobación o porque hoy no cumple lo que exige. token_id es el de
-- un token, el de una autorización OAuth o el de uno de sus tokens de acceso. authz la pregunta en los mismos sitios que la de SSO.
-- name: TokenOrgCut :one
SELECT (
    EXISTS (SELECT 1 FROM api_token_org_cuts x WHERE x.token_id = sqlc.arg(token_id)::uuid AND x.org_id = sqlc.arg(org_id)::uuid)
    OR EXISTS (SELECT 1 FROM trust_policy_org_cuts x WHERE x.policy_id = sqlc.arg(token_id)::uuid AND x.org_id = sqlc.arg(org_id)::uuid)
    OR EXISTS (SELECT 1 FROM oauth_grant_org_cuts x WHERE x.org_id = sqlc.arg(org_id)::uuid
         AND x.grant_id = ANY(ARRAY[sqlc.arg(token_id)::uuid, (SELECT t.grant_id FROM oauth_tokens t WHERE t.id = sqlc.arg(token_id)::uuid)]))
    OR jighub_token_sin_aprobar(sqlc.arg(token_id)::uuid, sqlc.arg(org_id)::uuid)
    OR EXISTS (SELECT 1 FROM org_agent_access v WHERE v.org_id = sqlc.arg(org_id)::uuid
         AND v.id = ANY(ARRAY[sqlc.arg(token_id)::uuid, (SELECT t.grant_id FROM oauth_tokens t WHERE t.id = sqlc.arg(token_id)::uuid)])
         AND (v.antes_sso OR v.antes_dos_pasos OR v.emisor_sin_dos_pasos))
)::boolean AS cut;
