-- +goose Up
-- Aprobación de tokens por quien es dueño antes de que entren en su organización (docs/diseno/tokens-con-sso.md,
-- «Aprobación de tokens»).
-- jighub:compatible: tablas, función y disparador nuevos; el binario anterior no los usa (y no aplica la exigencia).

-- Con fila, la organización la exige desde since.
CREATE TABLE org_token_approval_policy (
    org_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    since  timestamptz NOT NULL DEFAULT now(),
    set_by uuid REFERENCES users (id) ON DELETE SET NULL
);
SELECT jighub_rls_aplicar('org_token_approval_policy', NULL, NULL, 'estricta');

CREATE TABLE org_token_approvals (
    token_id    uuid NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    approved_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (token_id, org_id)
);
CREATE INDEX org_token_approvals_org ON org_token_approvals (org_id);
CREATE INDEX org_token_approvals_approved_by ON org_token_approvals (approved_by);
SELECT jighub_rls_aplicar('org_token_approvals', NULL, NULL, 'estricta');

-- La única definición de «espera aprobación»: la usan authz al decidir y la lista de quien es dueño. Solo alcanza a quien es
-- de la organización (miembro, con un rol o agente suyo): a los de fuera les queda lo que a cualquiera. Lo emitido antes de
-- exigirla por quien ya tenía acceso sigue entrando, y lo que emite un dueño no espera a nadie.
-- +goose StatementBegin
CREATE FUNCTION jighub_token_sin_aprobar(p_token uuid, p_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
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

-- Rotar no cambia el alcance: el token nuevo nace con las aprobaciones del viejo.
-- +goose StatementBegin
CREATE FUNCTION jighub_token_hereda_aprobaciones() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO org_token_approvals (token_id, org_id, approved_by, created_at)
    SELECT NEW.id, a.org_id, a.approved_by, a.created_at FROM org_token_approvals a WHERE a.token_id = NEW.rotated_from;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER api_tokens_hereda_aprobaciones AFTER INSERT ON api_tokens
    FOR EACH ROW WHEN (NEW.rotated_from IS NOT NULL) EXECUTE FUNCTION jighub_token_hereda_aprobaciones();

-- +goose Down
DROP TRIGGER api_tokens_hereda_aprobaciones ON api_tokens;
DROP FUNCTION jighub_token_hereda_aprobaciones();
DROP FUNCTION jighub_token_sin_aprobar(uuid, uuid);
SELECT jighub_rls_quitar('org_token_approvals');
DROP TABLE org_token_approvals;
SELECT jighub_rls_quitar('org_token_approval_policy');
DROP TABLE org_token_approval_policy;
