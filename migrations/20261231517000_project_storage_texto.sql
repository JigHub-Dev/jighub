-- +goose Up
-- El texto (project_text) que había la última vez que se midió el proyecto: si cambió, a su dueño le toca reparto. -1: sin medir
-- con esto (la primera vuelta mide todo una vez).
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la lee ni la escribe.
ALTER TABLE project_storage ADD COLUMN text_bytes bigint NOT NULL DEFAULT -1;

-- +goose Down
ALTER TABLE project_storage DROP COLUMN text_bytes;
