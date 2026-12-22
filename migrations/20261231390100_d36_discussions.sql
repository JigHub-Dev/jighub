-- +goose Up
-- jighub:compatible: columna opcional nueva; el binario anterior no la lee ni la escribe.
-- Quién cerró la discusión: quien la abrió solo reabre lo que cerró él (D36). En las ya cerradas queda sin saber, y entonces no.
ALTER TABLE discussions ADD COLUMN closed_by uuid;

-- +goose Down
ALTER TABLE discussions DROP COLUMN closed_by;
