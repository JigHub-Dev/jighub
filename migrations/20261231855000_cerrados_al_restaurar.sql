-- +goose Up
-- Un proyecto borrado del todo que volvió con un respaldo anterior: cerrado hasta que quien administra confirme el borrado o lo
-- salve (internal/web/borrados_restaurados.go).
-- jighub:compatible: columna nueva que la versión anterior no lee ni escribe.
ALTER TABLE projects ADD COLUMN restore_closed_at timestamptz;

-- +goose Down
ALTER TABLE projects DROP COLUMN restore_closed_at;
