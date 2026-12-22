-- +goose Up
-- SSO SAML 2.0 por organización (docs/CUENTAS-Y-PERMISOS.md, «SSO (SAML)»).
--
-- SAML es otra fila de `sso_connections` (el protocolo ya estaba en `protocol`). Una organización tiene UNA conexión, de OIDC o de
-- SAML: se cambia de protocolo borrando la conexión y creando otra, igual que se cambia de proveedor. Por eso el índice único pasa
-- de (org_id, protocol) a (org_id).
--
-- En una conexión SAML `issuer` guarda el entityID del proveedor (puede ser una URN, no solo https) y `client_id` y
-- `client_secret_sealed` quedan vacíos; en una OIDC las columnas `saml_*` quedan en su valor vacío. Las claves del SP (la
-- aplicación jighub frente al proveedor) se generan por conexión y se guardan cifradas con la clave maestra (internal/secretbox).

ALTER TABLE sso_connections DROP CONSTRAINT sso_connections_protocol_check;
ALTER TABLE sso_connections ADD CONSTRAINT sso_connections_protocol_check CHECK (protocol IN ('oidc', 'saml'));

ALTER TABLE sso_connections DROP CONSTRAINT sso_connections_issuer_https;
ALTER TABLE sso_connections ADD CONSTRAINT sso_connections_issuer_check CHECK (
    (protocol = 'oidc' AND issuer ~ '^https?://' AND client_id <> '')
    OR (protocol = 'saml' AND issuer <> '' AND length(issuer) <= 1024)
);

DROP INDEX sso_connections_org_protocol_key;
CREATE UNIQUE INDEX sso_connections_org_key ON sso_connections (org_id);

ALTER TABLE sso_connections
    -- Dirección de inicio de sesión del proveedor (SingleSignOnService con HTTP-Redirect).
    ADD COLUMN saml_sso_url text NOT NULL DEFAULT '',
    -- Certificados con los que el proveedor firma (X.509 en DER, base64). Varios mientras el proveedor rota el suyo.
    ADD COLUMN saml_idp_certs text[] NOT NULL DEFAULT '{}',
    -- De dónde se leyeron los metadatos (vacío si se escribieron a mano o se pegó el XML).
    ADD COLUMN saml_metadata_url text NOT NULL DEFAULT '',
    -- Atributos de la aserción de los que salen el correo y el nombre (vacío: se prueban los nombres habituales).
    ADD COLUMN saml_attr_email text NOT NULL DEFAULT '',
    ADD COLUMN saml_attr_name text NOT NULL DEFAULT '',
    -- Firmar las peticiones de entrada (AuthnRequest) con la clave del SP.
    ADD COLUMN saml_sign_requests boolean NOT NULL DEFAULT false,
    -- Aceptar respuestas que el proveedor manda sin que jighub las haya pedido (IdP-initiated). Apagado por omisión.
    ADD COLUMN saml_idp_initiated boolean NOT NULL DEFAULT false,
    -- Par de claves del SP (RSA 2048). La privada, cifrada (`aad` = «sso-saml:» + id, igual para la actual y la siguiente); el certificado va en los metadatos.
    ADD COLUMN saml_sp_key_sealed bytea NOT NULL DEFAULT '',
    ADD COLUMN saml_sp_cert text NOT NULL DEFAULT '',
    ADD COLUMN saml_sp_cert_expires timestamptz,
    -- Certificado siguiente (rotación en dos pasos): ya se publica en los metadatos, pero todavía no firma.
    ADD COLUMN saml_sp_next_key_sealed bytea NOT NULL DEFAULT '',
    ADD COLUMN saml_sp_next_cert text NOT NULL DEFAULT '',
    ADD COLUMN saml_sp_next_expires timestamptz;

-- Identificadores de aserción ya vistos: una aserción vale una sola vez. Cada fila se guarda hasta que la aserción vence (más la
-- tolerancia de reloj); se limpian las vencidas en cada entrada.
CREATE TABLE sso_saml_assertions (
    connection_id uuid NOT NULL REFERENCES sso_connections (id) ON DELETE CASCADE,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    assertion_id  text NOT NULL CHECK (length(assertion_id) BETWEEN 1 AND 512),
    expires_at    timestamptz NOT NULL,
    seen_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, assertion_id)
);
CREATE INDEX sso_saml_assertions_expires_idx ON sso_saml_assertions (expires_at);

SELECT jighub_rls_aplicar('sso_saml_assertions', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('sso_saml_assertions');
DROP TABLE sso_saml_assertions;
ALTER TABLE sso_connections
    DROP COLUMN saml_sp_next_expires, DROP COLUMN saml_sp_next_cert, DROP COLUMN saml_sp_next_key_sealed,
    DROP COLUMN saml_sp_cert_expires, DROP COLUMN saml_sp_cert, DROP COLUMN saml_sp_key_sealed,
    DROP COLUMN saml_idp_initiated, DROP COLUMN saml_sign_requests, DROP COLUMN saml_attr_name, DROP COLUMN saml_attr_email,
    DROP COLUMN saml_metadata_url, DROP COLUMN saml_idp_certs, DROP COLUMN saml_sso_url;
DROP INDEX sso_connections_org_key;
DELETE FROM sso_connections WHERE protocol = 'saml';
CREATE UNIQUE INDEX sso_connections_org_protocol_key ON sso_connections (org_id, protocol);
ALTER TABLE sso_connections DROP CONSTRAINT sso_connections_issuer_check;
ALTER TABLE sso_connections ADD CONSTRAINT sso_connections_issuer_https CHECK (issuer ~ '^https?://');
ALTER TABLE sso_connections DROP CONSTRAINT sso_connections_protocol_check;
ALTER TABLE sso_connections ADD CONSTRAINT sso_connections_protocol_check CHECK (protocol IN ('oidc'));
