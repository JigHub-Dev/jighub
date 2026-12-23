-- +goose Up
-- Qué puede entrar en un entorno (docs/diseno/despliegues.md): solo lo que ya está en el anterior, o solo un @N con versión
-- publicada. Todo se añade.
ALTER TABLE environments
    ADD COLUMN requires_previous boolean NOT NULL DEFAULT false,
    ADD COLUMN released_only     boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE environments DROP COLUMN released_only, DROP COLUMN requires_previous;
