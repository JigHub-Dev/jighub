-- +goose Up
-- Lo apartado para un `land`: jig lo va a contar en ese proyecto, así que el reparto se lo da a su tope en vez de restárselo del
-- hueco (internal/espacio, HoldLand).
ALTER TABLE storage_holds ADD COLUMN project_id uuid;

-- +goose Down
ALTER TABLE storage_holds DROP COLUMN project_id;
