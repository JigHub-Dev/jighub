-- +goose Up
-- Ver y cerrar sesiones y credenciales, marcable al aprobar `jh`. Ninguna sesión ni token dados antes lo ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['account.sessions']
WHERE client_id = 'jighub-terminal' AND NOT 'account.sessions' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s <> 'account.sessions')
WHERE client_id = 'jighub-terminal';
