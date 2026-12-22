-- +goose Up
-- jighub:compatible: una columna que puede quedar vacía; la versión anterior no la lee ni la escribe.
-- Orden a mano de las issues abiertas de un hito (docs/diseno/HITOS.md). Vacía, la issue va al final, por número.
ALTER TABLE issues ADD COLUMN milestone_rank integer;

-- +goose Down
ALTER TABLE issues DROP COLUMN milestone_rank;
