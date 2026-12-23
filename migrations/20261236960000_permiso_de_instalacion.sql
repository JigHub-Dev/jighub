-- +goose Up
-- jh puede pedir administrar la instalación. Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['instance.manage'] WHERE client_id = 'jighub-terminal' AND NOT 'instance.manage' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'instance.manage') WHERE client_id = 'jighub-terminal';
