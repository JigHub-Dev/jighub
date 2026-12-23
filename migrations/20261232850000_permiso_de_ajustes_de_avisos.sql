-- +goose Up
-- Cambiar los ajustes de avisos, marcable al aprobar `jh`. Ninguna sesión ni token dados antes lo ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['user.notification_settings']
WHERE client_id = 'jighub-terminal' AND NOT 'user.notification_settings' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s <> 'user.notification_settings')
WHERE client_id = 'jighub-terminal';
