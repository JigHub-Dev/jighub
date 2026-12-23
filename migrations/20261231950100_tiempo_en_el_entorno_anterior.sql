-- +goose Up
-- Tiempo mínimo que un @N tiene que llevar en el entorno anterior antes de subir (docs/diseno/despliegues.md). 0: ninguno.
-- Todo se añade.
ALTER TABLE environments
    ADD COLUMN previous_minutes integer NOT NULL DEFAULT 0 CHECK (previous_minutes BETWEEN 0 AND 43200);

-- +goose Down
ALTER TABLE environments DROP COLUMN previous_minutes;
