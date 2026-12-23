-- +goose Up
-- «Quién despliega» admite equipos además de personas (docs/diseno/despliegues.md). Las personas siguen en
-- environment_deployers. Todo se añade.
ALTER TABLE environments
    ADD COLUMN deployer_team_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(deployer_team_ids) <= 20);

-- +goose Down
ALTER TABLE environments DROP COLUMN deployer_team_ids;
