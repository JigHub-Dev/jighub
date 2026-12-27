-- +goose Up
SET lock_timeout = '5s';
-- jighub:compatible: columna nueva con valor por omisión; la versión anterior no la nombra.
-- Los @N que el escaneo de `#N` dejó atrás porque jig no dio a leerlos (internal/issues/link.go): se vuelven a mirar.
ALTER TABLE issue_scan_state ADD COLUMN unread bigint[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE issue_scan_state DROP COLUMN unread;
