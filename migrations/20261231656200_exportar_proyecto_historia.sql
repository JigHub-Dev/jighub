-- +goose Up
-- La historia del código en la exportación de un proyecto se pide aparte: lleva las firmas de cada confirmación.

-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la nombra.
ALTER TABLE project_exports ADD COLUMN with_history boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE project_exports DROP COLUMN with_history;
