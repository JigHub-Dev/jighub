-- +goose Up
-- Las tareas que tienen que haber salido bien en el mismo @N antes de que una ejecución salga (`needs` en jig.toml).
-- jighub:compatible: columna con valor por omisión; la versión anterior no la escribe.
ALTER TABLE task_runs ADD COLUMN needs text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE task_runs DROP COLUMN needs;
