-- Lo último avisado de los troncos que no son el principal (internal/live/troncos_vistos.go), para seguir desde ahí tras un
-- arranque. Se borra con la fila, como el cursor.
-- jighub:compatible: columna nueva que admite nulo; el binario anterior no la lee ni la escribe.
-- +goose Up
ALTER TABLE land_diary_cursor ADD COLUMN seen_trunks jsonb;

-- +goose Down
ALTER TABLE land_diary_cursor DROP COLUMN seen_trunks;
