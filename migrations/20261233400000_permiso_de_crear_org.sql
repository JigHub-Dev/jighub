-- +goose Up
-- jh puede pedir el permiso de crear organizaciones (org.create). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.create'] WHERE client_id = 'jighub-terminal' AND NOT 'org.create' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.create') WHERE client_id = 'jighub-terminal';
