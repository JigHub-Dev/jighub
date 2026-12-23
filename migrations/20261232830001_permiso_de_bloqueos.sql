-- +goose Up
-- Ver y cambiar los bloqueos personales, marcable al aprobar `jh`. Ninguna sesión ni token dados antes lo ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['user.blocks']
WHERE client_id = 'jighub-terminal' AND NOT 'user.blocks' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s <> 'user.blocks')
WHERE client_id = 'jighub-terminal';
