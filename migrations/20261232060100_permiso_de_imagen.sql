-- +goose Up
-- jh puede pedir el permiso de poner la imagen de un proyecto (project.image).
UPDATE oauth_apps SET scopes = scopes || ARRAY['project.image'] WHERE client_id = 'jighub-terminal' AND NOT 'project.image' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.image') WHERE client_id = 'jighub-terminal';
