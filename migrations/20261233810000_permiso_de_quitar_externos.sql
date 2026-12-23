-- +goose Up
-- jh puede pedir el permiso de quitar colaboradores externos (org.outside.remove). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.outside.remove'] WHERE client_id = 'jighub-terminal' AND NOT 'org.outside.remove' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.outside.remove') WHERE client_id = 'jighub-terminal';
