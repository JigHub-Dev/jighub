-- +goose Up
-- Autorizar tokens con SSO (docs/diseno/tokens-con-sso.md): la tabla de autorizaciones, lo que las anula solo y el aviso a quien
-- ya tiene credenciales en una organización que exige SSO.

-- La anulación cuelga de las claves ajenas: salir, la expulsión y la baja SCIM borran la pertenencia; desvincular o borrar la
-- conexión borra la identidad.
CREATE TABLE sso_token_authorizations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid NOT NULL,
    user_id       uuid NOT NULL,
    token_id      uuid REFERENCES api_tokens (id) ON DELETE CASCADE,
    grant_id      uuid REFERENCES oauth_grants (id) ON DELETE CASCADE,
    identity_id   uuid NOT NULL REFERENCES identities (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL REFERENCES sso_connections (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    created_ip    text NOT NULL DEFAULT '',
    FOREIGN KEY (org_id, user_id) REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT sso_token_authorizations_una_credencial CHECK (num_nonnulls(token_id, grant_id) = 1),
    UNIQUE (org_id, token_id),
    UNIQUE (org_id, grant_id)
);
CREATE INDEX sso_token_authorizations_persona ON sso_token_authorizations (org_id, user_id);
CREATE INDEX sso_token_authorizations_cuenta ON sso_token_authorizations (user_id);
CREATE INDEX sso_token_authorizations_token ON sso_token_authorizations (token_id);
CREATE INDEX sso_token_authorizations_grant ON sso_token_authorizations (grant_id);
CREATE INDEX sso_token_authorizations_identidad ON sso_token_authorizations (identity_id);
CREATE INDEX sso_token_authorizations_conexion ON sso_token_authorizations (connection_id);
SELECT jighub_rls_aplicar('sso_token_authorizations', NULL, NULL, 'estricta');

-- Lo que se cae por salir, desvincular o desactivar queda en la auditoría de la organización. Retirar a mano lo anota la web.
-- +goose StatementBegin
CREATE FUNCTION jighub_sso_token_anulado() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
    motivo text;
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    IF EXISTS (SELECT 1 FROM organizations WHERE id = OLD.org_id) THEN
        IF NOT EXISTS (SELECT 1 FROM org_members WHERE org_id = OLD.org_id AND user_id = OLD.user_id) THEN
            motivo := 'salió de la organización';
        ELSIF NOT EXISTS (SELECT 1 FROM identities WHERE id = OLD.identity_id) THEN
            motivo := 'se desvinculó su inicio de sesión único';
        ELSIF NOT EXISTS (SELECT 1 FROM sso_connections WHERE id = OLD.connection_id) THEN
            motivo := 'se borró la conexión SSO';
        ELSIF EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id AND disabled_at IS NOT NULL) THEN
            motivo := 'cuenta desactivada';
        END IF;
        IF motivo IS NOT NULL THEN
            INSERT INTO audit_events (org_id, actor_kind, action, resource_kind, resource_id, detail)
            VALUES (OLD.org_id, 'system', 'sso.token.annulled', 'user',
                coalesce((SELECT handle FROM users WHERE id = OLD.user_id), OLD.user_id::text),
                jsonb_build_object('motivo', motivo, 'credencial', coalesce(OLD.token_id, OLD.grant_id)::text));
        END IF;
    END IF;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER sso_token_authorizations_anulado AFTER DELETE ON sso_token_authorizations
    FOR EACH ROW EXECUTE FUNCTION jighub_sso_token_anulado();

-- +goose StatementBegin
CREATE FUNCTION jighub_sso_token_cuenta_desactivada() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    DELETE FROM sso_token_authorizations WHERE user_id = NEW.id;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_anula_tokens_sso AFTER UPDATE OF disabled_at ON users
    FOR EACH ROW WHEN (NEW.disabled_at IS NOT NULL AND OLD.disabled_at IS NULL)
    EXECUTE FUNCTION jighub_sso_token_cuenta_desactivada();

-- Una línea de auditoría por persona con credenciales propias o de sus agentes: de ahí sale su aviso de seguridad
-- (internal/notify/seguridad.go). La llaman esta migración y el disparador de «exigir SSO».
-- +goose StatementBegin
CREATE FUNCTION jighub_sso_avisar_credenciales(org uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO audit_events (org_id, actor_kind, action, resource_kind, resource_id, detail)
    SELECT o.id, 'system', 'sso.token.required', 'user', u.handle, jsonb_build_object('organización', o.slug)
      FROM organizations o
      JOIN org_members m ON m.org_id = o.id
      JOIN users u ON u.id = m.user_id AND u.kind = 'person' AND u.disabled_at IS NULL
     WHERE o.id = org AND o.require_sso
       AND EXISTS (SELECT 1 FROM users c WHERE (c.id = u.id OR c.responsible_user_id = u.id)
             AND (EXISTS (SELECT 1 FROM api_tokens t WHERE t.user_id = c.id AND t.revoked_at IS NULL AND t.expires_at > now())
               OR EXISTS (SELECT 1 FROM oauth_grants g WHERE g.user_id = c.id AND g.revoked_at IS NULL AND g.runner_id IS NULL)));
    PERFORM set_config('jighub.bypass', antes, true);
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_sso_avisar_al_exigir() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM jighub_sso_avisar_credenciales(NEW.id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER organizations_avisa_tokens_sso AFTER UPDATE OF require_sso ON organizations
    FOR EACH ROW WHEN (NEW.require_sso AND NOT OLD.require_sso)
    EXECUTE FUNCTION jighub_sso_avisar_al_exigir();

SELECT jighub_sso_avisar_credenciales(id) FROM organizations WHERE require_sso;

-- +goose Down
DROP TRIGGER organizations_avisa_tokens_sso ON organizations;
DROP FUNCTION jighub_sso_avisar_al_exigir();
DROP FUNCTION jighub_sso_avisar_credenciales(uuid);
DROP TRIGGER users_anula_tokens_sso ON users;
DROP FUNCTION jighub_sso_token_cuenta_desactivada();
SELECT jighub_rls_quitar('sso_token_authorizations');
DROP TABLE sso_token_authorizations;
DROP FUNCTION jighub_sso_token_anulado();
