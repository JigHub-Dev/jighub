-- +goose Up
-- Cuándo caduca lo que sostiene una conexión SSO, para avisar antes (internal/caducidad). El secreto de un cliente OIDC no
-- lo dice el proveedor: lo escribe la dueña. El de los certificados del proveedor SAML sale de ellos al guardarlos (el más
-- tardío: mientras quede uno vigente, se entra). El del certificado del SP ya estaba (saml_sp_cert_expires).
ALTER TABLE sso_connections
    ADD COLUMN client_secret_expires timestamptz,
    ADD COLUMN saml_idp_cert_expires timestamptz;

-- +goose Down
ALTER TABLE sso_connections DROP COLUMN saml_idp_cert_expires, DROP COLUMN client_secret_expires;
