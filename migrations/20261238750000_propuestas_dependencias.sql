-- Dependencias entre propuestas (proposals/depende.go): «depende de #N» sin estar hecha sobre ella. depends_on son números de
-- propuestas del mismo proyecto; mientras alguna no haya entrado, esta no se une.
-- +goose Up
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la escribe.
ALTER TABLE proposals ADD COLUMN depends_on integer[] NOT NULL DEFAULT '{}' CHECK (cardinality(depends_on) <= 10);

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS depends_on;
