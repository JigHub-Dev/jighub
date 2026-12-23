-- +goose Up
-- Quién puede dar el visto bueno en un entorno (docs/diseno/despliegues.md): personas y equipos elegidos. Vacíos los dos,
-- cualquiera con permiso de aprobar. Todo se añade.
ALTER TABLE environments
    ADD COLUMN approver_ids      uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(approver_ids) <= 20),
    ADD COLUMN approver_team_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(approver_team_ids) <= 20);

-- +goose Down
ALTER TABLE environments DROP COLUMN approver_team_ids, DROP COLUMN approver_ids;
