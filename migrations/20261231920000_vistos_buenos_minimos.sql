-- Cuántos vistos buenos pide «Pedir visto bueno para unir» (docs/diseno/REVISAR-PROPUESTAS.md). Solo cuenta con
-- review_required; 1 es lo de siempre.
-- jighub:compatible: una columna con valor por defecto; el binario anterior no la lee ni la escribe (y pide uno).
-- +goose Up
ALTER TABLE proposal_settings ADD COLUMN review_min integer NOT NULL DEFAULT 1 CHECK (review_min BETWEEN 1 AND 6);

-- +goose Down
ALTER TABLE proposal_settings DROP COLUMN review_min;
