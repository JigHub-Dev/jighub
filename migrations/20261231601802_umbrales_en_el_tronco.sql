-- +goose Up
-- Un umbral puede mirarse además en cada @N del principal (checks jighub/analisis y jighub/cobertura). Apagado de fábrica.
ALTER TABLE analysis_threshold ADD COLUMN trunk boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE analysis_threshold DROP COLUMN trunk;
