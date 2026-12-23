-- +goose Up
-- jh puede pedir el permiso de salir de una organización (org.leave). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.leave'] WHERE client_id = 'jighub-terminal' AND NOT 'org.leave' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.leave') WHERE client_id = 'jighub-terminal';
