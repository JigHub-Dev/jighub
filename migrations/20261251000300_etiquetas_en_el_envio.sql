-- +goose Up
-- El envío a git pone también las etiquetas de las versiones publicadas. tags_seen son las ya atendidas (puestas o no) y
-- tags_skipped las que no se pudieron poner, con su motivo, para la pantalla. Solo se añaden columnas.
ALTER TABLE project_push_mirrors ADD COLUMN tags_seen text[] NOT NULL DEFAULT '{}';
ALTER TABLE project_push_mirrors ADD COLUMN tags_skipped jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE project_push_mirrors DROP COLUMN tags_skipped;
ALTER TABLE project_push_mirrors DROP COLUMN tags_seen;
