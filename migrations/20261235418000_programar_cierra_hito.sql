-- La publicación programada de un borrador recuerda la casilla de cerrar su hito.
-- jighub:compatible: columna nueva con valor por defecto; el binario anterior no la lee ni la escribe.
-- +goose Up
ALTER TABLE releases ADD COLUMN publish_close_milestone boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE releases DROP COLUMN publish_close_milestone;
