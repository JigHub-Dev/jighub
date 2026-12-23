-- Reglas de organización y lo que un proyecto endurece (docs/diseno/reglas-de-organizacion.md).

-- name: GetOrgRules :one
SELECT * FROM org_rules WHERE org_id = $1;

-- tokens_since se fija al pasar de sin tope a con tope y ahí se queda: acortar el tope no devuelve el plazo de gracia a lo que
-- ya estaba bloqueado.
-- name: UpsertOrgRules :one
INSERT INTO org_rules AS o (org_id, max_visibility, require_review, max_token_days, tokens_since, updated_by)
VALUES (sqlc.arg(org_id), sqlc.arg(max_visibility), sqlc.arg(require_review), sqlc.narg(max_token_days),
        CASE WHEN sqlc.narg(max_token_days)::int IS NULL THEN NULL ELSE now() END, sqlc.arg(updated_by))
ON CONFLICT (org_id) DO UPDATE SET
    max_visibility = EXCLUDED.max_visibility,
    require_review = EXCLUDED.require_review,
    max_token_days = EXCLUDED.max_token_days,
    tokens_since = CASE WHEN EXCLUDED.max_token_days IS NULL THEN NULL
                        WHEN o.max_token_days IS NULL THEN now()
                        ELSE o.tokens_since END,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- name: GetProjectRules :one
SELECT * FROM project_rules WHERE project_id = $1;

-- name: UpsertProjectRules :one
INSERT INTO project_rules AS r (project_id, require_review, max_token_days, tokens_since, updated_by)
VALUES (sqlc.arg(project_id), sqlc.arg(require_review), sqlc.narg(max_token_days),
        CASE WHEN sqlc.narg(max_token_days)::int IS NULL THEN NULL ELSE now() END, sqlc.arg(updated_by))
ON CONFLICT (project_id) DO UPDATE SET
    require_review = EXCLUDED.require_review,
    max_token_days = EXCLUDED.max_token_days,
    tokens_since = CASE WHEN EXCLUDED.max_token_days IS NULL THEN NULL
                        WHEN r.max_token_days IS NULL THEN now()
                        ELSE r.tokens_since END,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- Las filas de jighub que apuntan a ese proyecto de jig y piden revisión: basta una.
-- name: ListJigProjectsRequiringReview :many
SELECT DISTINCT p.jigd_project FROM projects p
LEFT JOIN org_rules o ON o.org_id = p.org_id
LEFT JOIN project_rules r ON r.project_id = p.id
WHERE p.jigd_project = ANY (sqlc.arg(names)::text[]) AND (coalesce(o.require_review, false) OR coalesce(r.require_review, false))
  AND NOT p.jigd_doubt_taken; -- en duda y el nombre ya es de otra fila: sus reglas no pesan sobre ella

-- Los topes de días que rigen en una organización: el suyo (rule_id = la organización) y el de los proyectos pedidos.
-- name: ListTokenDayRules :many
SELECT o.org_id AS rule_id, o.max_token_days, o.tokens_since, o.tokens_cut_at, o.tokens_cut_days FROM org_rules o
WHERE o.org_id = sqlc.arg(org_id) AND o.max_token_days IS NOT NULL
UNION ALL
SELECT r.project_id AS rule_id, r.max_token_days, r.tokens_since, r.tokens_cut_at, r.tokens_cut_days FROM project_rules r
WHERE r.project_id = ANY (sqlc.arg(projects)::uuid[]) AND r.max_token_days IS NOT NULL
UNION ALL
-- El de toda la instalación (internal/politica): cae sobre la organización entera.
SELECT sqlc.arg(org_id)::uuid, d.value::int, s.value::timestamptz, NULL::timestamptz, NULL::int FROM instance_settings d
LEFT JOIN instance_settings s ON s.key = 'tope_dias_token_desde'
WHERE d.key = 'tope_dias_token';

-- El tope más corto de las organizaciones y proyectos nombrados (0 = sin tope), para emitir y rotar.
-- name: MinTokenDays :one
SELECT coalesce(min(d.days), 0)::int AS days FROM (
    SELECT o.max_token_days AS days FROM org_rules o
    WHERE o.org_id = ANY (sqlc.arg(orgs)::uuid[])
       OR o.org_id IN (SELECT p.org_id FROM projects p WHERE p.id = ANY (sqlc.arg(projects)::uuid[]))
    UNION ALL
    SELECT r.max_token_days AS days FROM project_rules r WHERE r.project_id = ANY (sqlc.arg(projects)::uuid[])
    UNION ALL
    SELECT value::int FROM instance_settings WHERE key = 'tope_dias_token'
) d;

-- ---------- lo que hoy no cumple: se lista y no se toca ----------

-- name: ListProjectsAboveMaxVisibility :many
SELECT p.slug, p.name, p.visibility FROM projects p JOIN org_rules o ON o.org_id = p.org_id
WHERE p.org_id = $1
  AND CASE p.visibility WHEN 'public' THEN 2 WHEN 'internal' THEN 1 ELSE 0 END
    > CASE o.max_visibility WHEN 'public' THEN 2 WHEN 'internal' THEN 1 ELSE 0 END
ORDER BY p.slug LIMIT 100;

-- Lo que la revisión exigida detiene: «traer del original» de los derivados. held dice si la regla ya rige sobre ese proyecto;
-- si no, es lo que se pararía al encenderla.
-- name: ListStoppedByReview :many
SELECT p.slug, p.name,
       (coalesce(o.require_review, false) OR coalesce(r.require_review, false))::boolean AS held
FROM projects p
LEFT JOIN org_rules o ON o.org_id = p.org_id
LEFT JOIN project_rules r ON r.project_id = p.id
WHERE p.org_id = sqlc.arg(org_id) AND p.archived_at IS NULL AND p.origin_project_id IS NOT NULL
  AND (sqlc.narg(project_id)::uuid IS NULL OR p.id = sqlc.narg(project_id))
ORDER BY p.slug LIMIT 100;

-- Tokens vivos más largos que el tope que llegan a la organización: los que nombran un proyecto suyo y, sin lista, los de
-- quien es de ella o tiene un rol en un proyecto suyo (o los de sus agentes). Sin el nombre del token: es de quien lo creó.
-- blocked: se emitió con la regla ya puesta, o se revocó su plazo de gracia, y por eso no sirve aquí. pending: cuántos de
-- todos (no solo de los que se listan) siguen sirviendo.
-- name: ListTokensOverOrgRule :many
SELECT t.prefix, u.handle, t.created_at, t.expires_at,
       coalesce(t.created_at >= o.tokens_since
           OR (t.created_at < o.tokens_cut_at AND t.expires_at - t.created_at > o.tokens_cut_days * interval '1 day' + interval '1 minute'), false)::boolean AS blocked,
       (count(*) FILTER (WHERE NOT coalesce(t.created_at >= o.tokens_since
           OR (t.created_at < o.tokens_cut_at AND t.expires_at - t.created_at > o.tokens_cut_days * interval '1 day' + interval '1 minute'), false)) OVER ())::bigint AS pending
FROM api_tokens t
JOIN users u ON u.id = t.user_id
JOIN org_rules o ON o.org_id = $1
WHERE t.revoked_at IS NULL AND t.expires_at > now()
  AND t.expires_at - t.created_at > o.max_token_days * interval '1 day' + interval '1 minute'
  AND (t.project_ids && ARRAY(SELECT p.id FROM projects p WHERE p.org_id = $1)
       OR t.project_ids IS NULL AND (u.responsible_org_id = $1
           OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = $1 AND (m.user_id = u.id OR m.user_id = u.responsible_user_id))
           OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN projects p ON p.id = pr.project_id WHERE p.org_id = $1 AND pr.user_id = u.id)))
ORDER BY blocked, t.expires_at LIMIT 100;

-- Permisos de aplicaciones y máquinas: se renuevan solos, así que dejan de servir en la organización en ends_at. pending:
-- cuántos ya pasaron esos días desde que se aprobaron y siguen sirviendo por el plazo de gracia.
-- name: ListGrantsOverOrgRule :many
SELECT a.name AS app, u.handle, g.created_at,
       least(greatest(g.created_at, o.tokens_since) + o.max_token_days * interval '1 day',
           CASE WHEN g.created_at < o.tokens_cut_at THEN g.created_at + o.tokens_cut_days * interval '1 day' END)::timestamptz AS ends_at,
       (count(*) FILTER (WHERE g.created_at < now() - o.max_token_days * interval '1 day'
           AND least(greatest(g.created_at, o.tokens_since) + o.max_token_days * interval '1 day',
               CASE WHEN g.created_at < o.tokens_cut_at THEN g.created_at + o.tokens_cut_days * interval '1 day' END) > now()) OVER ())::bigint AS pending
FROM oauth_grants g
JOIN oauth_apps a ON a.id = g.app_id
JOIN users u ON u.id = g.user_id
JOIN org_rules o ON o.org_id = $1
WHERE o.max_token_days IS NOT NULL AND g.revoked_at IS NULL AND g.runner_id IS NULL
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.expires_at > now())
  AND (g.org_ids @> ARRAY[$1::uuid]
       OR g.project_ids && ARRAY(SELECT p.id FROM projects p WHERE p.org_id = $1)
       OR g.org_ids IS NULL AND g.project_ids IS NULL AND (
           EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = $1 AND m.user_id = u.id)
           OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN projects p ON p.id = pr.project_id WHERE p.org_id = $1 AND pr.user_id = u.id)))
ORDER BY ends_at LIMIT 100;

-- name: ListScimTokensOverOrgRule :many
SELECT s.name, s.created_at, s.expires_at FROM scim_tokens s
JOIN org_rules o ON o.org_id = s.org_id
WHERE s.org_id = $1 AND s.revoked_at IS NULL AND s.expires_at > now()
  AND s.expires_at - s.created_at > o.max_token_days * interval '1 day' + interval '1 minute'
ORDER BY s.expires_at;

-- ---------- revocar lo que no cumple ----------

-- Lo que solo sirve en la organización se revoca del todo: los tokens de sus agentes y los que solo nombran proyectos suyos.
-- name: RevokeTokensOnlyOfOrg :many
UPDATE api_tokens t SET revoked_at = now(), revoked_by = sqlc.arg(revoker)::uuid
FROM users u, org_rules o
WHERE o.org_id = sqlc.arg(org_id) AND u.id = t.user_id AND t.revoked_at IS NULL AND t.expires_at > now()
  AND t.expires_at - t.created_at > o.max_token_days * interval '1 day' + interval '1 minute'
  AND (u.responsible_org_id = o.org_id
       OR cardinality(t.project_ids) > 0 AND t.project_ids <@ ARRAY(SELECT p.id FROM projects p WHERE p.org_id = o.org_id))
RETURNING t.id, t.prefix, u.handle;

-- name: RevokeGrantsOnlyOfOrg :many
UPDATE oauth_grants g SET revoked_at = now(), revoked_by = sqlc.arg(revoker)::uuid, revoked_reason = sqlc.arg(reason)::text
FROM users u, org_rules o
WHERE o.org_id = sqlc.arg(org_id) AND u.id = g.user_id AND g.revoked_at IS NULL AND g.runner_id IS NULL
  AND g.created_at < now() - o.max_token_days * interval '1 day'
  AND (u.responsible_org_id = o.org_id
       OR cardinality(coalesce(g.org_ids, '{}')) + cardinality(coalesce(g.project_ids, '{}')) > 0
          AND coalesce(g.org_ids, '{}') <@ ARRAY[o.org_id]
          AND coalesce(g.project_ids, '{}') <@ ARRAY(SELECT p.id FROM projects p WHERE p.org_id = o.org_id))
RETURNING g.id;

-- name: RevokeScimTokensOverOrgRule :many
UPDATE scim_tokens s SET revoked_at = now(), revoked_by = sqlc.arg(revoker)::uuid
FROM org_rules o
WHERE o.org_id = s.org_id AND s.org_id = sqlc.arg(org_id) AND s.revoked_at IS NULL AND s.expires_at > now()
  AND s.expires_at - s.created_at > o.max_token_days * interval '1 day' + interval '1 minute'
RETURNING s.id;

-- El resto (lo que también sirve fuera) deja de servir aquí: pierde el plazo de gracia.
-- name: CutOrgTokens :exec
UPDATE org_rules SET tokens_cut_at = now(), tokens_cut_days = max_token_days WHERE org_id = $1;

-- name: CutProjectTokens :exec
UPDATE project_rules SET tokens_cut_at = now(), tokens_cut_days = max_token_days WHERE project_id = $1;

-- Cuántas credenciales emitidas antes del tope del proyecto siguen sirviendo en él.
-- name: CountCredentialsOverProjectRule :one
SELECT ((SELECT count(*) FROM api_tokens t JOIN users u ON u.id = t.user_id
         WHERE t.revoked_at IS NULL AND t.expires_at > now()
           AND t.expires_at - t.created_at > r.max_token_days * interval '1 day' + interval '1 minute'
           AND NOT coalesce(t.created_at >= r.tokens_since
               OR (t.created_at < r.tokens_cut_at AND t.expires_at - t.created_at > r.tokens_cut_days * interval '1 day' + interval '1 minute'), false)
           AND (t.project_ids @> ARRAY[p.id]
                OR t.project_ids IS NULL AND (u.responsible_org_id = p.org_id
                    OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND (m.user_id = u.id OR m.user_id = u.responsible_user_id))
                    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = u.id))))
      + (SELECT count(*) FROM oauth_grants g
         WHERE g.revoked_at IS NULL AND g.runner_id IS NULL
           AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.expires_at > now())
           AND g.created_at < now() - r.max_token_days * interval '1 day'
           AND least(greatest(g.created_at, r.tokens_since) + r.max_token_days * interval '1 day',
                   CASE WHEN g.created_at < r.tokens_cut_at THEN g.created_at + r.tokens_cut_days * interval '1 day' END) > now()
           AND (g.org_ids @> ARRAY[p.org_id] OR g.project_ids @> ARRAY[p.id]
                OR g.org_ids IS NULL AND g.project_ids IS NULL AND (
                    EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = g.user_id)
                    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = g.user_id)))))::bigint AS pending
FROM project_rules r JOIN projects p ON p.id = r.project_id
WHERE r.project_id = $1 AND r.max_token_days IS NOT NULL;
