-- +goose Up
-- La aprobación de tokens alcanza también a las autorizaciones OAuth, las sesiones de jig y jh y las políticas de identidad
-- de CI (docs/diseno/tokens-con-sso.md, «Aprobación de tokens»): sin esto se rodeaba aprobando una sesión o creando una
-- política.
-- jighub:compatible: tablas, columna anulable y disparador nuevos, y la misma función con más alcance; el binario anterior
-- no los escribe (lo que espera aprobación lo ve igual esperando y no lo puede aprobar).

CREATE TABLE oauth_grant_org_approvals (
    grant_id    uuid NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    approved_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (grant_id, org_id)
);
CREATE INDEX oauth_grant_org_approvals_org ON oauth_grant_org_approvals (org_id);
CREATE INDEX oauth_grant_org_approvals_approved_by ON oauth_grant_org_approvals (approved_by);
SELECT jighub_rls_aplicar('oauth_grant_org_approvals', NULL, NULL, 'estricta');

CREATE TABLE trust_policy_org_approvals (
    policy_id   uuid NOT NULL REFERENCES trust_policies (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    approved_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (policy_id, org_id)
);
CREATE INDEX trust_policy_org_approvals_org ON trust_policy_org_approvals (org_id);
CREATE INDEX trust_policy_org_approvals_approved_by ON trust_policy_org_approvals (approved_by);
SELECT jighub_rls_aplicar('trust_policy_org_approvals', NULL, NULL, 'estricta');

-- Renovar una política vigente no es emitir otra; revivir una que ya había caducado, sí: cuenta desde que revivió.
ALTER TABLE trust_policies ADD COLUMN revived_at timestamptz;
-- +goose StatementBegin
CREATE FUNCTION jighub_politica_ci_revivida() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.revived_at := now();
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER trust_policies_revivida BEFORE UPDATE OF expires_at ON trust_policies
    FOR EACH ROW WHEN (OLD.expires_at <= now() AND NEW.expires_at > now()) EXECUTE FUNCTION jighub_politica_ci_revivida();

-- Sigue siendo la única definición de «espera aprobación». p_token es el de un token, el de una autorización o sesión (o uno
-- de sus tokens de acceso) o el de una política de CI. Responde por una sesión quien la aprobó (en una aplicación, la propia
-- persona) y por una política, quien la creó o la confirmó por última vez: lo de un dueño no espera.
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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_token_sin_aprobar(p_token uuid, p_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1
          FROM org_token_approval_policy p
          JOIN api_tokens t ON t.id = p_token
          JOIN users u ON u.id = t.user_id
         WHERE p.org_id = p_org
           AND (coalesce(u.responsible_org_id = p.org_id, false)
                OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND NOT e.unaccepted)
                OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id))
           AND (t.created_at >= p.since
                OR NOT (coalesce(u.responsible_org_id = p.org_id, false) AND u.created_at < p.since
                        OR EXISTS (SELECT 1 FROM org_members e WHERE e.org_id = p.org_id AND e.user_id = u.id AND e.created_at < p.since)
                        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = p.org_id AND r.user_id = u.id AND r.created_at < p.since)))
           AND NOT EXISTS (SELECT 1 FROM org_members o WHERE o.org_id = p.org_id AND o.user_id = t.created_by
                             AND o.role = 'owner' AND NOT o.unaccepted)
           AND NOT EXISTS (SELECT 1 FROM org_token_approvals a WHERE a.org_id = p.org_id AND a.token_id = t.id))
$$;
-- +goose StatementEnd
DROP TRIGGER trust_policies_revivida ON trust_policies;
DROP FUNCTION jighub_politica_ci_revivida();
ALTER TABLE trust_policies DROP COLUMN revived_at;
SELECT jighub_rls_quitar('trust_policy_org_approvals');
DROP TABLE trust_policy_org_approvals;
SELECT jighub_rls_quitar('oauth_grant_org_approvals');
DROP TABLE oauth_grant_org_approvals;
