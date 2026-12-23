-- +goose Up
-- Grupo de concurrencia de una ejecución (docs/diseno/TAREAS-EN-RUNNERS.md): en un grupo solo una tiene el turno, es decir, está
-- enviada a jig y viva; las demás esperan en jighub. Vacío: sin grupo.
-- jighub:compatible: columna con valor por omisión; la versión anterior no la escribe.
ALTER TABLE task_runs ADD COLUMN concurrency_group text NOT NULL DEFAULT '';
-- jighub:compatible: la versión anterior deja el grupo vacío y el índice no mira esas filas.
CREATE UNIQUE INDEX task_runs_turn_idx ON task_runs (project_id, concurrency_group)
    WHERE concurrency_group <> '' AND state IN ('queued', 'running') AND dispatched_at IS NOT NULL;

-- +goose Down
DROP INDEX task_runs_turn_idx;
ALTER TABLE task_runs DROP COLUMN concurrency_group;
