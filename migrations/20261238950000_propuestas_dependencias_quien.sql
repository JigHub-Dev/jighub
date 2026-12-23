-- Quién puso cada dependencia (proposals/depende.go): la que puso quien puede unir solo la quita quien puede unir, y la que
-- puso una persona no la quita un agente. Se apuntan las que NO llevan esa protección: lo que no está aquí es del lado seguro.
-- depends_free: de depends_on, las puso quien no podía unir.
-- +goose Up
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la escribe.
ALTER TABLE proposals ADD COLUMN depends_free integer[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS depends_free;
