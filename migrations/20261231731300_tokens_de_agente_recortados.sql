-- +goose Up
-- Tokens de agente que no cumplen SSO o dos pasos (docs/diseno/tokens-con-sso.md, «Los agentes»): desde cuándo exige cada
-- organización cada cosa, y a qué token se le quitó el acceso a cuál.

-- El recorte es definitivo: la fila solo se va con el token o con la organización. authz la mira con la de SSO
-- (SSOTokenShut), así que allí el token no vale lo que dé después el rol del agente ni un proyecto traspasado.
CREATE TABLE api_token_org_cuts (
    token_id   uuid NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    cut_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (token_id, org_id)
);
CREATE INDEX api_token_org_cuts_org ON api_token_org_cuts (org_id);
CREATE INDEX api_token_org_cuts_cut_by ON api_token_org_cuts (cut_by);
SELECT jighub_rls_aplicar('api_token_org_cuts', NULL, NULL, 'estricta');

-- Rotar no devuelve el acceso: el token nuevo nace con los recortes del viejo.
-- +goose StatementBegin
CREATE FUNCTION jighub_token_hereda_recortes() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO api_token_org_cuts (token_id, org_id, cut_by, created_at)
    SELECT NEW.id, c.org_id, c.cut_by, c.created_at FROM api_token_org_cuts c WHERE c.token_id = NEW.rotated_from;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER api_tokens_hereda_recortes AFTER INSERT ON api_tokens
    FOR EACH ROW WHEN (NEW.rotated_from IS NOT NULL) EXECUTE FUNCTION jighub_token_hereda_recortes();

-- Desde cuándo está encendida cada política. Un token de agente emitido antes no pasó por ella.
CREATE TABLE org_token_policy_since (
    org_id       uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    sso_since    timestamptz,
    strong_since timestamptz
);
SELECT jighub_rls_aplicar('org_token_policy_since', NULL, NULL, 'estricta');

-- +goose StatementBegin
CREATE FUNCTION jighub_politica_desde() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    IF NEW.require_sso AND NOT OLD.require_sso THEN
        INSERT INTO org_token_policy_since (org_id, sso_since) VALUES (NEW.id, now())
        ON CONFLICT (org_id) DO UPDATE SET sso_since = now();
    END IF;
    IF NEW.require_strong_auth AND NOT OLD.require_strong_auth THEN
        INSERT INTO org_token_policy_since (org_id, strong_since) VALUES (NEW.id, now())
        ON CONFLICT (org_id) DO UPDATE SET strong_since = now();
    END IF;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER organizations_politica_desde AFTER UPDATE OF require_sso, require_strong_auth ON organizations
    FOR EACH ROW EXECUTE FUNCTION jighub_politica_desde();

-- Las que ya exigen algo: no se sabe desde cuándo, así que cuenta desde ahora. Lo emitido hasta aquí se enseña a quien
-- es dueño, que decide.
INSERT INTO org_token_policy_since (org_id, sso_since, strong_since)
SELECT id, CASE WHEN require_sso THEN now() END, CASE WHEN require_strong_auth THEN now() END
  FROM organizations WHERE require_sso OR require_strong_auth;

-- +goose Down
DROP TRIGGER organizations_politica_desde ON organizations;
DROP FUNCTION jighub_politica_desde();
SELECT jighub_rls_quitar('org_token_policy_since');
DROP TABLE org_token_policy_since;
DROP TRIGGER api_tokens_hereda_recortes ON api_tokens;
DROP FUNCTION jighub_token_hereda_recortes();
SELECT jighub_rls_quitar('api_token_org_cuts');
DROP TABLE api_token_org_cuts;
