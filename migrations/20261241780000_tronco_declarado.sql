-- +goose Up
-- Historia subida con jig (jig 307): cuándo se indexó aquí; NULL es que no es declarada. La fila guarda la fecha del origen en
-- landed_at, y lo declarado no cuenta como «sin probar» (internal/web/declarado_historia.go).
-- jighub:compatible: columna nueva que admite NULL; el binario anterior no la escribe.
ALTER TABLE trunk_index ADD COLUMN declared_at timestamptz;

-- +goose Down
ALTER TABLE trunk_index DROP COLUMN declared_at;
