-- +goose Up
-- Cuándo y desde dónde se autenticó por última vez una aplicación con su secreto de cliente (el vigente o el anterior). Lo ve
-- quien es dueña de la aplicación (internal/oauthsrv/uso_del_secreto.go, internal/tokens/usos.go).
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.
ALTER TABLE oauth_apps
    ADD COLUMN secret_last_used_at timestamptz,
    ADD COLUMN secret_last_used_ip text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE oauth_apps DROP COLUMN secret_last_used_ip, DROP COLUMN secret_last_used_at;
