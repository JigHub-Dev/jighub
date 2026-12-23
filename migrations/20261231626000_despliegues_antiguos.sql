-- +goose Up
-- Poner un @N anterior al que hay en un entorno lo decide una persona. replaces_tx es lo que había puesto cuando esa persona
-- dio el visto bueno (o lo pidió con su sesión): si cambia, el visto bueno ya no vale.
ALTER TABLE deployments ADD COLUMN replaces_tx bigint;
ALTER TABLE task_runs ADD COLUMN environment text NOT NULL DEFAULT '';
ALTER TABLE task_runs ADD COLUMN replaces_tx bigint;

-- +goose Down
ALTER TABLE task_runs DROP COLUMN replaces_tx;
ALTER TABLE task_runs DROP COLUMN environment;
ALTER TABLE deployments DROP COLUMN replaces_tx;
