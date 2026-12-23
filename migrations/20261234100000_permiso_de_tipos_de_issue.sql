-- +goose Up
-- jh puede pedir el permiso de definir los tipos de issue de una organización (org.issue_types). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.issue_types'] WHERE client_id = 'jighub-terminal' AND NOT 'org.issue_types' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.issue_types') WHERE client_id = 'jighub-terminal';
