-- +goose Up
-- jh puede pedir el permiso de definir propiedades de proyectos (org.properties).
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.properties'] WHERE client_id = 'jighub-terminal' AND NOT 'org.properties' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.properties') WHERE client_id = 'jighub-terminal';
