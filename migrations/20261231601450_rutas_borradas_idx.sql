-- La lista de archivos borrados de un proyecto, del más nuevo al más viejo, sin recorrer las rutas que siguen vivas.
-- +goose Up
CREATE INDEX path_current_borradas ON path_current (project_id, tx DESC, path) WHERE NOT live;

-- +goose Down
DROP INDEX path_current_borradas;
