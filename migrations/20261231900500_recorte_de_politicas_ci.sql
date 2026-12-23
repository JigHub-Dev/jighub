-- +goose Up
-- El recorte de los agentes de organización alcanza también sus políticas de identidad de CI.
CREATE TABLE trust_policy_org_cuts (
    policy_id  uuid NOT NULL REFERENCES trust_policies (id) ON DELETE CASCADE,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    cut_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (policy_id, org_id)
);
CREATE INDEX trust_policy_org_cuts_org ON trust_policy_org_cuts (org_id);
CREATE INDEX trust_policy_org_cuts_cut_by ON trust_policy_org_cuts (cut_by);
SELECT jighub_rls_aplicar('trust_policy_org_cuts', NULL, NULL, 'estricta');

-- created_at de una política es la última vez que una persona la creó o la renovó: la renovación pone otra vez 90 días.
CREATE OR REPLACE VIEW agent_credentials WITH (security_invoker = true) AS
SELECT t.id, 'token'::text AS kind, t.name::text AS name, t.user_id, t.created_by AS issuer, t.project_ids, NULL::uuid[] AS org_ids,
       t.created_at, t.last_used_at, (t.expires_at > now())::boolean AS live
  FROM api_tokens t WHERE t.revoked_at IS NULL
UNION ALL
SELECT g.id, 'sesion'::text, coalesce(nullif(g.machine, ''), a.name)::text, g.user_id, g.approved_by, g.project_ids, g.org_ids,
       g.created_at, g.last_used_at,
       EXISTS (SELECT 1 FROM oauth_tokens o WHERE o.grant_id = g.id AND o.revoked_at IS NULL AND o.expires_at > now())
  FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id WHERE g.revoked_at IS NULL
UNION ALL
SELECT p.id, 'ci'::text, p.name::text, p.agent_id, p.created_by,
       CASE WHEN p.project_id IS NOT NULL THEN ARRAY[p.project_id] END, CASE WHEN p.project_id IS NULL THEN ARRAY[p.org_id] END,
       GREATEST(p.created_at, p.expires_at - interval '90 days'), p.last_used_at, (p.enabled AND p.expires_at > now())
  FROM trust_policies p;

-- +goose Down
CREATE OR REPLACE VIEW agent_credentials WITH (security_invoker = true) AS
SELECT t.id, 'token'::text AS kind, t.name::text AS name, t.user_id, t.created_by AS issuer, t.project_ids, NULL::uuid[] AS org_ids,
       t.created_at, t.last_used_at, (t.expires_at > now())::boolean AS live
  FROM api_tokens t WHERE t.revoked_at IS NULL
UNION ALL
SELECT g.id, 'sesion'::text, coalesce(nullif(g.machine, ''), a.name)::text, g.user_id, g.approved_by, g.project_ids, g.org_ids,
       g.created_at, g.last_used_at,
       EXISTS (SELECT 1 FROM oauth_tokens o WHERE o.grant_id = g.id AND o.revoked_at IS NULL AND o.expires_at > now())
  FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id WHERE g.revoked_at IS NULL;
SELECT jighub_rls_quitar('trust_policy_org_cuts');
DROP TABLE trust_policy_org_cuts;
