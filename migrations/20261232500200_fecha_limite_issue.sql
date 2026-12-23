-- +goose Up
-- jighub:compatible: una columna que puede quedar vacía; la versión anterior no la lee ni la escribe.
-- Fecha límite de un issue. El índice es el de la pasada que avisa de los que vencen (internal/jobs/fecha_limite.go).
ALTER TABLE issues ADD COLUMN due_on date;
CREATE INDEX issues_due_idx ON issues (due_on) WHERE state = 'open' AND due_on IS NOT NULL;

-- +goose Down
DROP INDEX issues_due_idx;
ALTER TABLE issues DROP COLUMN due_on;
