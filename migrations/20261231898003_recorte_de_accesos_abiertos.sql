-- +goose Up
-- Las reglas de una organización (SSO, dos pasos) rigen a los agentes de organización al usar el acceso, no solo al emitirlo, y
-- su recorte alcanza también a las autorizaciones OAuth y las sesiones de jig (docs/diseno/tokens-con-sso.md, «Los agentes»).

CREATE TABLE oauth_grant_org_cuts (
    grant_id   uuid NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    cut_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (grant_id, org_id)
);
CREATE INDEX oauth_grant_org_cuts_org ON oauth_grant_org_cuts (org_id);
CREATE INDEX oauth_grant_org_cuts_cut_by ON oauth_grant_org_cuts (cut_by);
SELECT jighub_rls_aplicar('oauth_grant_org_cuts', NULL, NULL, 'estricta');

-- Desde cuándo llega la cuenta a la organización: por pertenencia, por rol o por equipo. NULL: no llega.
-- +goose StatementBegin
CREATE FUNCTION jighub_acceso_desde(en uuid, cuenta uuid) RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT min(x.created_at) FROM (
        SELECT m.created_at FROM org_members m WHERE m.org_id = en AND m.user_id = cuenta
        UNION ALL
        SELECT pr.created_at FROM project_roles_live pr WHERE pr.org_id = en AND pr.user_id = cuenta
        UNION ALL
        SELECT GREATEST(tm.created_at, pr.created_at)::timestamptz
          FROM team_reach tm JOIN project_roles_live pr ON pr.team_id = tm.team_id AND pr.org_id = tm.org_id
         WHERE tm.org_id = en AND tm.user_id = cuenta
    ) x
$$;
-- +goose StatementEnd

-- Lo que puede estar abierto: tokens y autorizaciones OAuth (las sesiones de jig lo son) sin revocar. live: todavía sirve.
CREATE VIEW agent_credentials WITH (security_invoker = true) AS
SELECT t.id, 'token'::text AS kind, t.name::text AS name, t.user_id, t.created_by AS issuer, t.project_ids, NULL::uuid[] AS org_ids,
       t.created_at, t.last_used_at, (t.expires_at > now())::boolean AS live
  FROM api_tokens t WHERE t.revoked_at IS NULL
UNION ALL
SELECT g.id, 'sesion'::text, coalesce(nullif(g.machine, ''), a.name)::text, g.user_id, g.approved_by, g.project_ids, g.org_ids,
       g.created_at, g.last_used_at,
       EXISTS (SELECT 1 FROM oauth_tokens o WHERE o.grant_id = g.id AND o.revoked_at IS NULL AND o.expires_at > now())
  FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id WHERE g.revoked_at IS NULL;

-- Los accesos de agentes de organización frente a lo que exige cada organización a la que llegan. Es la única definición de
-- «no cumple»: la usan la lista de quien es dueño y el corte al usar (TokenOrgCut).
CREATE VIEW org_agent_access WITH (security_invoker = true) AS
SELECT o.id AS org_id, c.id, c.kind, c.name, c.user_id, c.issuer, c.project_ids, c.org_ids, c.created_at, c.last_used_at, c.live,
       (o.require_sso AND c.created_at < GREATEST(coalesce(s.sso_since, o.created_at), jighub_acceso_desde(o.id, u.id)))::boolean AS antes_sso,
       (o.require_strong_auth AND c.created_at < GREATEST(coalesce(s.strong_since, o.created_at), jighub_acceso_desde(o.id, u.id)))::boolean AS antes_dos_pasos,
       (o.require_strong_auth AND EXISTS (
           SELECT 1 FROM org_members e WHERE e.org_id = o.id AND e.user_id = c.issuer AND NOT e.unaccepted
              AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = e.user_id)
              AND NOT EXISTS (SELECT 1 FROM user_totp f WHERE f.user_id = e.user_id AND f.confirmed_at IS NOT NULL)))::boolean AS emisor_sin_dos_pasos
  FROM organizations o
  LEFT JOIN org_token_policy_since s ON s.org_id = o.id
 CROSS JOIN agent_credentials c
  JOIN users u ON u.id = c.user_id AND u.kind = 'agent' AND u.responsible_org_id IS NOT NULL AND u.disabled_at IS NULL
 WHERE (o.require_sso OR o.require_strong_auth) AND jighub_acceso_desde(o.id, u.id) IS NOT NULL;

-- +goose Down
DROP VIEW org_agent_access;
DROP VIEW agent_credentials;
DROP FUNCTION jighub_acceso_desde(uuid, uuid);
SELECT jighub_rls_quitar('oauth_grant_org_cuts');
DROP TABLE oauth_grant_org_cuts;
