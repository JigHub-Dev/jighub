-- Cuánto de outside_bytes puso cada autor ({cuenta: bytes}, con 0 quien escribió teniendo rol): al borrar un texto se resta lo
-- que sumó, aunque su rol haya cambiado desde entonces. Quien no está es de antes: decide su rol de ahora.
-- +goose Up
ALTER TABLE project_text ADD COLUMN outside_by jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE project_text DROP COLUMN outside_by;
