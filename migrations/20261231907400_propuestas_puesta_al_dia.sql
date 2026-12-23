-- Cadenas al día (proposals/cadena.go): por qué no se pudo poner al día sola una encadenada. restack_for dice para qué situación
-- vale (su versión, la de la de abajo y su @N): si algo de eso cambia, deja de valer sin tener que borrarlo.
-- jighub:compatible: columnas nuevas que pueden ser nulas; el binario anterior no las escribe.
-- +goose Up
ALTER TABLE proposals ADD COLUMN restack_for text, ADD COLUMN restack_why text;

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS restack_why, DROP COLUMN IF EXISTS restack_for;
