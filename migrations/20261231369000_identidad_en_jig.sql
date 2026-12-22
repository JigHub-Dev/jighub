-- +goose Up
-- Qué proyecto de jig registró cada fila (internal/accounts/identidad.go). `jigd_created_ms`: su fecha de creación según
-- `project_info`; vacía hasta la primera lectura. `jigd_doubt_ms`: jig tiene con ese nombre otro proyecto, creado en esa fecha, y
-- falta que alguien decida; mientras, la fila es privada y `jigd_doubt_visibility` recuerda cómo estaba. `jigd_unlinked_name`: se
-- decidió que era otro y la fila se desligó de ese nombre. `jigd_doubt_taken`: otra fila sí es la del proyecto de ahora, así que
-- el nombre no se bloquea; solo la fila en duda. `jigd_project_id`: el identificador que jig da al proyecto, si lo da.
ALTER TABLE projects ADD COLUMN jigd_created_ms bigint;
ALTER TABLE projects ADD COLUMN jigd_doubt_ms bigint;
ALTER TABLE projects ADD COLUMN jigd_doubt_visibility text;
ALTER TABLE projects ADD COLUMN jigd_unlinked_name text;
ALTER TABLE projects ADD COLUMN jigd_doubt_taken boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN jigd_project_id text;

-- +goose Down
ALTER TABLE projects DROP COLUMN jigd_project_id;
ALTER TABLE projects DROP COLUMN jigd_doubt_taken;
ALTER TABLE projects DROP COLUMN jigd_unlinked_name;
ALTER TABLE projects DROP COLUMN jigd_doubt_visibility;
ALTER TABLE projects DROP COLUMN jigd_doubt_ms;
ALTER TABLE projects DROP COLUMN jigd_created_ms;
