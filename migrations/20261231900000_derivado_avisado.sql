-- +goose Up
-- Cuándo se avisó al original de este derivado (webhooks, project.derived): se avisa una sola vez por copia.
ALTER TABLE projects ADD COLUMN derived_announced_at timestamptz;

-- +goose Down
ALTER TABLE projects DROP COLUMN derived_announced_at;
