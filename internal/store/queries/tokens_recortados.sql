-- Tokens de agente que no cumplen SSO o dos pasos (internal/tokens/politica_org.go).

-- Los tokens vigentes de agentes de una organización (esta u otra) que entran en esta sin haber pasado por lo que exige. Los
-- agentes de una persona no salen: el 2FA y el SSO ya se les exigen en cada petición a través de ella. Entran los que se
-- emitieron antes de encender la política o antes de que el agente tuviera acceso aquí, y los que emitió un miembro que hoy
-- no tiene dos pasos. Nada de lo que devuelve es de otra organización.
-- name: ListOrgTokensNotComplying :many
WITH org AS (
    SELECT o.id, o.require_sso, o.require_strong_auth,
           coalesce(s.sso_since, 'infinity'::timestamptz) AS sso_since,
           coalesce(s.strong_since, 'infinity'::timestamptz) AS strong_since
      FROM organizations o LEFT JOIN org_token_policy_since s ON s.org_id = o.id
     WHERE o.id = sqlc.arg(org_id)::uuid AND (o.require_sso OR o.require_strong_auth)
), acceso AS (
    SELECT m.user_id, m.created_at FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid
    UNION ALL
    SELECT pr.user_id, pr.created_at FROM project_roles_live pr WHERE pr.org_id = sqlc.arg(org_id)::uuid AND pr.user_id IS NOT NULL
    UNION ALL
    SELECT tm.user_id, GREATEST(tm.created_at, pr.created_at)::timestamptz
      FROM team_reach tm JOIN project_roles_live pr ON pr.team_id = tm.team_id AND pr.org_id = tm.org_id
     WHERE tm.org_id = sqlc.arg(org_id)::uuid
), desde AS (
    SELECT user_id, min(created_at)::timestamptz AS desde FROM acceso GROUP BY user_id
), vigentes AS (
    SELECT t.id, t.name, t.created_at, t.last_used_at, t.created_by,
           u.handle, u.display_name,
           (u.responsible_org_id = org.id)::boolean AS propio,
           (org.require_sso AND t.created_at < GREATEST(org.sso_since, d.desde))::boolean AS antes_sso,
           (org.require_strong_auth AND t.created_at < GREATEST(org.strong_since, d.desde))::boolean AS antes_dos_pasos,
           (org.require_strong_auth AND EXISTS (
               SELECT 1 FROM org_members e WHERE e.org_id = org.id AND e.user_id = t.created_by AND NOT e.unaccepted
                  AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = e.user_id)
                  AND NOT EXISTS (SELECT 1 FROM user_totp f WHERE f.user_id = e.user_id AND f.confirmed_at IS NOT NULL)))::boolean AS emisor_sin_dos_pasos
      FROM org
      JOIN desde d ON true
      JOIN users u ON u.id = d.user_id AND u.kind = 'agent' AND u.responsible_org_id IS NOT NULL AND u.disabled_at IS NULL
      JOIN api_tokens t ON t.user_id = u.id AND t.revoked_at IS NULL AND t.expires_at > now()
     WHERE (t.project_ids IS NULL OR EXISTS (SELECT 1 FROM projects p WHERE p.org_id = org.id AND p.id = ANY(t.project_ids)))
       AND NOT EXISTS (SELECT 1 FROM api_token_org_cuts x WHERE x.token_id = t.id AND x.org_id = org.id)
)
SELECT v.id, v.name, v.created_at, v.last_used_at, v.handle, v.display_name, v.propio, v.antes_sso, v.antes_dos_pasos,
       v.emisor_sin_dos_pasos,
       coalesce((SELECT p.handle FROM users p JOIN org_members e ON e.user_id = p.id AND e.org_id = sqlc.arg(org_id)::uuid
                  WHERE p.id = v.created_by AND NOT e.unaccepted), '')::text AS emisor
  FROM vigentes v
 WHERE v.antes_sso OR v.antes_dos_pasos OR v.emisor_sin_dos_pasos
 ORDER BY v.handle, v.created_at, v.id;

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

-- ¿Se le quitó a este token el acceso a la organización? authz la pregunta en los mismos sitios que la de SSO.
-- name: TokenOrgCut :one
SELECT EXISTS (
    SELECT 1 FROM api_token_org_cuts WHERE token_id = sqlc.arg(token_id)::uuid AND org_id = sqlc.arg(org_id)::uuid
)::boolean AS cut;
