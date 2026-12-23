-- +goose Up
-- El tronco del derivado del que se propuso (vacío: principal). Cada tronco numera sus cambios aparte: sin él, source_from_tx y
-- source_to_tx no dicen de dónde salen. La versión anterior no nombra la columna y sigue insertando con el valor por omisión.
ALTER TABLE proposals ADD COLUMN source_trunk text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE proposals DROP COLUMN source_trunk;
