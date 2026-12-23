-- +goose Up
-- jh puede pedir el permiso de cambiar la página de una organización (org.profile). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.profile'] WHERE client_id = 'jighub-terminal' AND NOT 'org.profile' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.profile') WHERE client_id = 'jighub-terminal';
