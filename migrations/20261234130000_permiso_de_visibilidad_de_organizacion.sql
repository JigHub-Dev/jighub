-- +goose Up
-- jh puede pedir el permiso de hacer pública o privada una organización (org.visibility). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.visibility'] WHERE client_id = 'jighub-terminal' AND NOT 'org.visibility' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.visibility') WHERE client_id = 'jighub-terminal';
