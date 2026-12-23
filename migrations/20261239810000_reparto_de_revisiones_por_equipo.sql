-- +goose Up
-- Cómo se reparte entre sus personas lo que se le pide revisar a un equipo (docs: ayuda «Revisión», internal/review).
-- review_method vacío es apagado, como hasta ahora. Todo se añade.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las escribe.
ALTER TABLE teams
    ADD COLUMN review_method text NOT NULL DEFAULT '' CHECK (review_method IN ('', 'turno', 'carga')),
    ADD COLUMN review_count smallint NOT NULL DEFAULT 1 CHECK (review_count BETWEEN 1 AND 10);

-- +goose Down
ALTER TABLE teams DROP COLUMN review_method, DROP COLUMN review_count;
