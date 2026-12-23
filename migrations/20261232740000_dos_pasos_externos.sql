-- +goose Up
-- «Exigir dos pasos» alcanza a los colaboradores externos: lo que emitió o aprobó para un agente uno sin dos pasos ni
-- passkey se corta igual que lo de un miembro (org_agent_access.emisor_sin_dos_pasos).
CREATE OR REPLACE VIEW org_agent_access WITH (security_invoker = true) AS
SELECT o.id AS org_id, c.id, c.kind, c.name, c.user_id, c.issuer, c.project_ids, c.org_ids, c.created_at, c.last_used_at, c.live,
       (o.require_sso AND c.created_at < GREATEST(coalesce(s.sso_since, o.created_at), jighub_acceso_desde(o.id, u.id)))::boolean AS antes_sso,
       (o.require_strong_auth AND c.created_at < GREATEST(coalesce(s.strong_since, o.created_at), jighub_acceso_desde(o.id, u.id)))::boolean AS antes_dos_pasos,
       (o.require_strong_auth
           AND (EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = o.id AND e.user_id = c.issuer AND NOT e.unaccepted)
                OR (EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = o.id AND r.user_id = c.issuer)
                    AND NOT EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = o.id AND e.user_id = c.issuer)))
           AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = c.issuer)
           AND NOT EXISTS (SELECT 1 FROM user_totp f WHERE f.user_id = c.issuer AND f.confirmed_at IS NOT NULL))::boolean AS emisor_sin_dos_pasos
  FROM organizations o
  LEFT JOIN org_token_policy_since s ON s.org_id = o.id
 CROSS JOIN agent_credentials c
  JOIN users u ON u.id = c.user_id AND u.kind = 'agent' AND u.responsible_org_id IS NOT NULL AND u.disabled_at IS NULL
 WHERE (o.require_sso OR o.require_strong_auth) AND jighub_acceso_desde(o.id, u.id) IS NOT NULL;

-- +goose Down
CREATE OR REPLACE VIEW org_agent_access WITH (security_invoker = true) AS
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
