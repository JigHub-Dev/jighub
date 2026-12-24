-- Hasta dónde llegaba el diario de cada tronco de jig la última vez que jighub dejó el proyecto leído y sin nada pendiente
-- (internal/live/marcas.go): al arrancar solo se lee lo que cambió. marks es {tronco: {epoch, seq}} y marked_by la versión de
-- jighub que lo leyó. Se borra con la fila, como el cursor.
-- jighub:compatible: columnas nuevas que admiten nulo; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE land_diary_cursor ADD COLUMN marks jsonb;
ALTER TABLE land_diary_cursor ADD COLUMN marked_by text;

-- +goose Down
ALTER TABLE land_diary_cursor DROP COLUMN marked_by;
ALTER TABLE land_diary_cursor DROP COLUMN marks;
