-- Cadenas al día (proposals/puesta_al_dia.go): la que no se pudo poner al día sola se vuelve a probar con una espera que
-- crece. restack_tries son los intentos en la situación de restack_for; restack_again_at, cuándo toca (nulo: ya no).
-- jighub:compatible: columnas nuevas, una con valor por defecto y otra nula; el binario anterior no las escribe.
-- +goose Up
ALTER TABLE proposals ADD COLUMN restack_tries integer NOT NULL DEFAULT 0, ADD COLUMN restack_again_at timestamptz;

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS restack_again_at, DROP COLUMN IF EXISTS restack_tries;
