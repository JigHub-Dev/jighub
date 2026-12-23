-- +goose Up
-- jh puede pedir el permiso de leer el resumen de seguridad de una organización (org.security.read).
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.security.read'] WHERE client_id = 'jighub-terminal' AND NOT 'org.security.read' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.security.read') WHERE client_id = 'jighub-terminal';
