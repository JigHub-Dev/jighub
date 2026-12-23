-- +goose Up
-- Rotar un token no le pide otra vez la aprobación a quien ya la tenía por antigüedad (docs/diseno/tokens-con-sso.md,
-- «Aprobación de tokens»): el rotado responde por la emisión de la que viene, no por la hora de la rotación.
-- jighub:compatible: columnas anulables, disparador nuevo y la misma función; el binario anterior no las escribe (el
-- disparador las pone) ni las lee.

-- Cuándo y quién emitió el primero de la cadena de rotaciones. Sin origen (no es una rotación) valen created_at y
-- created_by. Van en la fila para que sigan si el anterior se borra. origin_by no apunta con clave a la cuenta: solo sirve
-- para saber si hoy es dueña, y una cuenta borrada no lo es.
ALTER TABLE api_tokens ADD COLUMN origin_at timestamptz;
ALTER TABLE api_tokens ADD COLUMN origin_by uuid;

-- Solo pasa de uno a otro si el nuevo no alcanza más que el anterior: misma cuenta, ningún permiso ni proyecto de más.
-- Nadie más escribe las dos columnas.
-- +goose StatementBegin
CREATE FUNCTION jighub_token_hereda_origen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.origin_at := NULL;
    NEW.origin_by := NULL;
    SELECT coalesce(o.origin_at, o.created_at), CASE WHEN o.origin_at IS NULL THEN o.created_by ELSE o.origin_by END
      INTO NEW.origin_at, NEW.origin_by
      FROM api_tokens o
     WHERE o.id = NEW.rotated_from AND o.user_id = NEW.user_id AND NEW.permissions <@ o.permissions
       AND (o.project_ids IS NULL OR coalesce(NEW.project_ids <@ o.project_ids, false));
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER api_tokens_hereda_origen BEFORE INSERT ON api_tokens
    FOR EACH ROW EXECUTE FUNCTION jighub_token_hereda_origen();

-- Las cadenas que ya existen.
WITH RECURSIVE cadena AS (
    SELECT t.id, t.user_id, t.permissions, t.project_ids, t.created_at AS desde, t.created_by AS por
      FROM api_tokens t WHERE t.rotated_from IS NULL
    UNION ALL
    SELECT h.id, h.user_id, h.permissions, h.project_ids, c.desde, c.por
      FROM api_tokens h JOIN cadena c ON h.rotated_from = c.id
     WHERE h.user_id = c.user_id AND h.permissions <@ c.permissions
       AND (c.project_ids IS NULL OR coalesce(h.project_ids <@ c.project_ids, false))
)
UPDATE api_tokens t SET origin_at = c.desde, origin_by = c.por
  FROM cadena c
 WHERE c.id = t.id AND t.rotated_from IS NOT NULL
   AND (t.revoked_at IS NOT NULL OR cardinality(t.project_ids) IS DISTINCT FROM 0);

-- La misma definición de «espera aprobación»; en los tokens, la fecha y quien emitió son los del origen.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_token_sin_aprobar(p_token uuid, p_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1
          FROM org_token_approval_policy p
         CROSS JOIN LATERAL (
              SELECT a.id, a.user_id, CASE WHEN a.origin_at IS NULL THEN a.created_by ELSE a.origin_by END AS issuer,
                     coalesce(a.origin_at, a.created_at) AS created_at
                FROM api_tokens a WHERE a.id = p_token
              UNION ALL
              SELECT g.id, g.user_id, coalesce(g.approved_by, g.user_id), g.created_at FROM oauth_grants g
               WHERE g.id = ANY(ARRAY[p_token, (SELECT o.grant_id FROM oauth_tokens o WHERE o.id = p_token)])
              UNION ALL
              SELECT c.id, c.agent_id, c.created_by, coalesce(c.revived_at, c.created_at) FROM trust_policies c
               WHERE c.id = p_token AND c.org_id = p.org_id
          ) t
          JOIN users u ON u.id = t.user_id
         WHERE p.org_id = p_org
           AND (coalesce(u.responsible_org_id = p.org_id, false)
                OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND NOT e.unaccepted)
                OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id))
           AND (t.created_at >= p.since
                OR NOT (coalesce(u.responsible_org_id = p.org_id, false) AND u.created_at < p.since
                        OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND e.created_at < p.since)
                        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id AND r.created_at < p.since)))
           AND NOT EXISTS (SELECT 1 FROM org_members o WHERE o.org_id = p.org_id AND o.user_id = t.issuer
                             AND o.role = 'owner' AND NOT o.unaccepted)
           AND NOT EXISTS (SELECT 1 FROM org_token_approvals x WHERE x.org_id = p.org_id AND x.token_id = t.id)
           AND NOT EXISTS (SELECT 1 FROM oauth_grant_org_approvals x WHERE x.org_id = p.org_id AND x.grant_id = t.id)
           AND NOT EXISTS (SELECT 1 FROM trust_policy_org_approvals x WHERE x.org_id = p.org_id AND x.policy_id = t.id))
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_token_sin_aprobar(p_token uuid, p_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1
          FROM org_token_approval_policy p
         CROSS JOIN LATERAL (
              SELECT a.id, a.user_id, a.created_by AS issuer, a.created_at FROM api_tokens a WHERE a.id = p_token
              UNION ALL
              SELECT g.id, g.user_id, coalesce(g.approved_by, g.user_id), g.created_at FROM oauth_grants g
               WHERE g.id = ANY(ARRAY[p_token, (SELECT o.grant_id FROM oauth_tokens o WHERE o.id = p_token)])
              UNION ALL
              SELECT c.id, c.agent_id, c.created_by, coalesce(c.revived_at, c.created_at) FROM trust_policies c
               WHERE c.id = p_token AND c.org_id = p.org_id
          ) t
          JOIN users u ON u.id = t.user_id
         WHERE p.org_id = p_org
           AND (coalesce(u.responsible_org_id = p.org_id, false)
                OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND NOT e.unaccepted)
                OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id))
           AND (t.created_at >= p.since
                OR NOT (coalesce(u.responsible_org_id = p.org_id, false) AND u.created_at < p.since
                        OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND e.created_at < p.since)
                        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id AND r.created_at < p.since)))
           AND NOT EXISTS (SELECT 1 FROM org_members o WHERE o.org_id = p.org_id AND o.user_id = t.issuer
                             AND o.role = 'owner' AND NOT o.unaccepted)
           AND NOT EXISTS (SELECT 1 FROM org_token_approvals x WHERE x.org_id = p.org_id AND x.token_id = t.id)
           AND NOT EXISTS (SELECT 1 FROM oauth_grant_org_approvals x WHERE x.org_id = p.org_id AND x.grant_id = t.id)
           AND NOT EXISTS (SELECT 1 FROM trust_policy_org_approvals x WHERE x.org_id = p.org_id AND x.policy_id = t.id))
$$;
-- +goose StatementEnd
DROP TRIGGER api_tokens_hereda_origen ON api_tokens;
DROP FUNCTION jighub_token_hereda_origen();
ALTER TABLE api_tokens DROP COLUMN origin_by;
ALTER TABLE api_tokens DROP COLUMN origin_at;
