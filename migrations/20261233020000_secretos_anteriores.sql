-- +goose Up
-- El secreto anterior de una aplicación OAuth y la clave de firma anterior de un destino de auditoría siguen valiendo un día
-- tras rotar, para cambiarlos en el otro lado sin cortes (docs/ROTAR-CLAVES.md).
-- jighub:compatible: columnas nuevas con valor por omisión; la versión anterior no las lee.
ALTER TABLE oauth_apps ADD COLUMN previous_secret_hash bytea NOT NULL DEFAULT '', ADD COLUMN previous_secret_until timestamptz;
ALTER TABLE audit_streams ADD COLUMN previous_secret_sealed bytea NOT NULL DEFAULT '', ADD COLUMN previous_secret_until timestamptz;

-- +goose Down
ALTER TABLE oauth_apps DROP COLUMN previous_secret_hash, DROP COLUMN previous_secret_until;
ALTER TABLE audit_streams DROP COLUMN previous_secret_sealed, DROP COLUMN previous_secret_until;
