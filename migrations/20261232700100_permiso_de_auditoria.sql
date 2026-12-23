-- +goose Up
-- jh puede pedir el permiso de leer la auditoría de una organización (org.audit.read).
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.audit.read'] WHERE client_id = 'jighub-terminal' AND NOT 'org.audit.read' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.audit.read') WHERE client_id = 'jighub-terminal';
