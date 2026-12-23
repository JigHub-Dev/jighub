-- +goose Up
-- Gestionar equipos, marcable al aprobar `jh`. Ninguna sesión ni token dados antes lo ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.teams']
WHERE client_id = 'jighub-terminal' AND NOT 'org.teams' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s <> 'org.teams')
WHERE client_id = 'jighub-terminal';
