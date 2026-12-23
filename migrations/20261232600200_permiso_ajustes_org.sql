-- +goose Up
-- jh puede pedir el permiso de cambiar lo que una organización pone a sus proyectos (org.defaults).
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.defaults'] WHERE client_id = 'jighub-terminal' AND NOT 'org.defaults' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.defaults') WHERE client_id = 'jighub-terminal';
