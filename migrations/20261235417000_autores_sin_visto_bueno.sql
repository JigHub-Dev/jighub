-- Un entorno puede negar el visto bueno a quien escribió lo que entra, también en lo pedido por una persona (antes solo en lo
-- que jighub pide solo). Apagado por defecto.
-- jighub:compatible: columna nueva con valor por defecto; el binario anterior no la lee ni la escribe.
-- +goose Up
ALTER TABLE environments ADD COLUMN authors_excluded boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE environments DROP COLUMN authors_excluded;
