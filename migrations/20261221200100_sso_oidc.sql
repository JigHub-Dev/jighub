-- +goose Up
-- Inicio de sesión único (SSO) con OIDC por organización (docs/CUENTAS-Y-PERMISOS.md, «SSO (OIDC)»).
--
-- `sso_connections` lleva el protocolo en `protocol` para que SAML 2.0 sea otra fila de la misma tabla (con sus propias
-- columnas más adelante) y no otra tabla. `org_domains` es el registro global de dominios verificados: un dominio solo
-- lo puede tener verificado una organización de toda la instalación, así que esta tabla no se aísla por organización
-- (lo que guarda, un dominio y un reto TXT, es público de todos modos).

CREATE TABLE sso_connections (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id               uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    protocol             text NOT NULL DEFAULT 'oidc' CHECK (protocol IN ('oidc')),
    name                 text NOT NULL DEFAULT '',
    issuer               text NOT NULL,
    client_id            text NOT NULL,
    -- Cifrado con la clave maestra (internal/secretbox); `aad` = «sso:» + id de la conexión.
    client_secret_sealed bytea NOT NULL,
    -- Dominios de correo que pueden entrar por esta conexión (subconjunto de los verificados de la organización).
    allowed_domains      text[] NOT NULL DEFAULT '{}',
    state                text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'active')),
    -- Rol del alta al primer acceso. Nunca owner: un dueño lo nombra otro dueño.
    default_role         text NOT NULL DEFAULT 'reader' CHECK (default_role IN ('reader', 'contributor', 'maintainer')),
    jit_enabled          boolean NOT NULL DEFAULT true,
    -- Valores de `amr` del id_token con los que el proveedor da fe de un segundo factor (por ejemplo mfa, hwk). Vacío: el
    -- SSO no sustituye a la verificación en dos pasos de jighub.
    accepted_amr         text[] NOT NULL DEFAULT '{}',
    -- Cuánto vale una sesión como «sesión SSO reciente» para las organizaciones que exigen SSO.
    session_hours        integer NOT NULL DEFAULT 168 CHECK (session_hours BETWEEN 1 AND 720),
    -- Última entrada de prueba que salió bien con esta configuración; activar la conexión la exige.
    tested_at            timestamptz,
    created_by           uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sso_connections_issuer_https CHECK (issuer ~ '^https?://')
);
CREATE UNIQUE INDEX sso_connections_org_protocol_key ON sso_connections (org_id, protocol);

CREATE TABLE org_domains (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    domain            text NOT NULL,
    -- Valor que debe publicarse como TXT en `_jighub-challenge.<dominio>`.
    token             text NOT NULL,
    verified_at       timestamptz,
    last_check_at     timestamptz,
    last_check_error  text NOT NULL DEFAULT '',
    created_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_domains_format CHECK (domain = lower(domain) AND domain ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' AND length(domain) <= 253)
);
CREATE UNIQUE INDEX org_domains_org_domain_key ON org_domains (org_id, domain);
CREATE UNIQUE INDEX org_domains_verified_key ON org_domains (domain) WHERE verified_at IS NOT NULL;

-- Solo la conexión queda aislada por organización (Row Level Security del modo cloud).
ALTER TABLE sso_connections ENABLE ROW LEVEL SECURITY;
ALTER TABLE sso_connections FORCE ROW LEVEL SECURITY;
CREATE POLICY aislada_por_org ON sso_connections USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id));

-- «Exigir SSO»: los miembros solo abren los recursos de la organización con una sesión SSO reciente de ella.
ALTER TABLE organizations ADD COLUMN require_sso boolean NOT NULL DEFAULT false;

-- La sesión recuerda por qué conexión entró y cuándo (nula si entró con passkey, GitHub o Google).
ALTER TABLE sessions
    ADD COLUMN sso_connection_id uuid REFERENCES sso_connections (id) ON DELETE SET NULL,
    ADD COLUMN sso_at timestamptz;

-- El reto de segundo factor guarda la conexión para que, al aceptarse el código, la sesión siga siendo SSO.
ALTER TABLE second_factor_challenges
    ADD COLUMN sso_connection_id uuid REFERENCES sso_connections (id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE second_factor_challenges DROP COLUMN sso_connection_id;
ALTER TABLE sessions DROP COLUMN sso_at, DROP COLUMN sso_connection_id;
ALTER TABLE organizations DROP COLUMN require_sso;
DROP TABLE org_domains;
DROP TABLE sso_connections;
