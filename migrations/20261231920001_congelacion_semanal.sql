-- Congelación que se repite cada semana (docs/diseno/VENTANAS-DE-CONGELACION.md, «Cada semana»).
-- jighub:compatible: solo una columna con valor por omisión; la versión anterior la pasa por alto y no repite.
-- +goose Up
ALTER TABLE freeze_windows ADD COLUMN repeat_weekly boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE freeze_windows DROP COLUMN repeat_weekly;
