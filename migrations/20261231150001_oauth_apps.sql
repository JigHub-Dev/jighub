-- +goose Up
-- Servidor OAuth 2.1 de jighub para aplicaciones de terceros y clientes MCP (internal/oauthsrv, docs/CUENTAS-Y-PERMISOS.md
-- «OAuth 2.1 y MCP»). Todo secreto (secreto de cliente, código, token de acceso, token de refresco) se guarda solo como SHA-256.
--
-- Aislamiento (docs/diseno/RLS-INVENTARIO.md):
--   - oauth_apps, oauth_grants, oauth_codes, oauth_tokens son GLOBALES, como api_tokens y sessions: una aplicación la crea una
--     persona o una organización y la ven al consentir las personas de cualquier organización; la autorización y sus tokens son
--     de una persona. Por eso el dueño es `owner_org_id` y no `org_id`.
--   - oauth_org_settings y oauth_org_apps son DE ORGANIZACIÓN (política «solo apps aprobadas» y su lista de aprobadas).

CREATE TABLE oauth_apps (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id         text NOT NULL UNIQUE,
    name              text NOT NULL,
    description       text NOT NULL DEFAULT '',
    homepage_url      text NOT NULL DEFAULT '',
    logo              bytea,
    logo_type         text NOT NULL DEFAULT '',
    owner_user_id     uuid REFERENCES users (id) ON DELETE CASCADE,
    owner_org_id      uuid REFERENCES organizations (id) ON DELETE CASCADE,
    -- registrada por RFC 7591 (sin dueño, siempre pública, con alcances acotados)
    dynamic           boolean NOT NULL DEFAULT false,
    registered_ip     text NOT NULL DEFAULT '',
    confidential      boolean NOT NULL,
    secret_hash       bytea,
    secret_hint       text NOT NULL DEFAULT '',
    secret_rotated_at timestamptz,
    redirect_uris     text[] NOT NULL,
    scopes            text[] NOT NULL,
    created_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_apps_owner CHECK (
        (dynamic AND owner_user_id IS NULL AND owner_org_id IS NULL AND NOT confidential)
        OR (NOT dynamic AND num_nonnulls(owner_user_id, owner_org_id) = 1)),
    CONSTRAINT oauth_apps_secret CHECK (confidential = (secret_hash IS NOT NULL)),
    CONSTRAINT oauth_apps_redirects CHECK (cardinality(redirect_uris) BETWEEN 1 AND 10),
    CONSTRAINT oauth_apps_scopes CHECK (cardinality(scopes) > 0)
);
CREATE INDEX oauth_apps_owner_user_idx ON oauth_apps (owner_user_id) WHERE owner_user_id IS NOT NULL;
CREATE INDEX oauth_apps_owner_org_idx ON oauth_apps (owner_org_id) WHERE owner_org_id IS NOT NULL;
CREATE INDEX oauth_apps_dynamic_idx ON oauth_apps (created_at) WHERE dynamic;

-- Lo que una persona autorizó a una aplicación. Es la «familia» de sus tokens: revocarla los anula todos.
-- org_ids y project_ids nulos a la vez: todo a lo que la persona tiene acceso (los tokens nunca pueden más que ella).
CREATE TABLE oauth_grants (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_id         uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scopes         text[] NOT NULL,
    org_ids        uuid[],
    project_ids    uuid[],
    resource       text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_used_at   timestamptz,
    last_used_ip   text,
    revoked_at     timestamptz,
    revoked_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    revoked_reason text NOT NULL DEFAULT '',
    CONSTRAINT oauth_grants_scopes CHECK (cardinality(scopes) > 0)
);
CREATE INDEX oauth_grants_user_idx ON oauth_grants (user_id, created_at DESC) WHERE revoked_at IS NULL;
CREATE INDEX oauth_grants_app_idx ON oauth_grants (app_id);

-- Códigos de autorización: de un solo uso y 60 s. grant_id queda al canjearlos, para revocar la familia si se reusan.
CREATE TABLE oauth_codes (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code_hash      bytea NOT NULL UNIQUE,
    app_id         uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scopes         text[] NOT NULL,
    org_ids        uuid[],
    project_ids    uuid[],
    resource       text NOT NULL DEFAULT '',
    redirect_uri   text NOT NULL,
    code_challenge text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL,
    used_at        timestamptz,
    grant_id       uuid REFERENCES oauth_grants (id) ON DELETE SET NULL
);
CREATE INDEX oauth_codes_expires_idx ON oauth_codes (expires_at);

-- Tokens de acceso (`jh_oat_…`, 1 h) y de refresco (`jh_ort_…`, 30 días, de un solo uso: cada canje emite otro).
CREATE TABLE oauth_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    grant_id     uuid NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('access', 'refresh')),
    token_hash   bytea NOT NULL UNIQUE,
    scopes       text[] NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    last_used_at timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX oauth_tokens_grant_idx ON oauth_tokens (grant_id);
CREATE INDEX oauth_tokens_expires_idx ON oauth_tokens (expires_at);

-- Política de la organización sobre aplicaciones de terceros: sin fila o con require_approval falso, cualquier aplicación puede
-- pedir acceso a lo de la organización (cada persona consiente por sí misma); con ella, solo las aprobadas por un dueño.
-- Las aplicaciones de la propia organización no necesitan aprobación.
CREATE TABLE oauth_org_settings (
    org_id           uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    require_approval boolean NOT NULL DEFAULT false,
    updated_by       uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE oauth_org_apps (
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_id      uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    approved_by uuid REFERENCES users (id) ON DELETE SET NULL,
    approved_at timestamptz NOT NULL DEFAULT now(),
    -- nombre y cliente de la aplicación tal como estaban al aprobarla: la lista de la organización los muestra aunque la
    -- aplicación (de otra organización) no se vea desde esta
    app_name    text NOT NULL DEFAULT '',
    client_id   text NOT NULL DEFAULT '',
    PRIMARY KEY (org_id, app_id)
);

SELECT jighub_rls_aplicar('oauth_org_settings', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('oauth_org_apps', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('oauth_org_apps');
SELECT jighub_rls_quitar('oauth_org_settings');
DROP TABLE oauth_org_apps;
DROP TABLE oauth_org_settings;
DROP TABLE oauth_tokens;
DROP TABLE oauth_codes;
DROP TABLE oauth_grants;
DROP TABLE oauth_apps;
