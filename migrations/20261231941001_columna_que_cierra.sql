-- +goose Up
-- jighub:compatible: una columna con valor por omisión; la versión anterior no la lee ni la escribe.
-- «Al llegar a esta columna, cerrar el issue» (docs/TABLEROS.md, «Columnas que cierran»).
ALTER TABLE board_options ADD COLUMN closes_issue boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE board_options DROP COLUMN closes_issue;
