-- +goose Up
-- jh puede pedir el permiso de encender y apagar secciones al copiar ajustes (project.sections).
UPDATE oauth_apps SET scopes = scopes || ARRAY['project.sections'] WHERE client_id = 'jighub-terminal' AND NOT 'project.sections' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.sections') WHERE client_id = 'jighub-terminal';
