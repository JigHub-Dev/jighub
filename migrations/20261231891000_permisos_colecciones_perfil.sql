-- +goose Up
-- Colecciones y perfil propio, marcables al aprobar `jh`. Ninguna sesión ni token dados antes los ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY(
    SELECT s FROM unnest(ARRAY['org.collections', 'user.profile']) s WHERE NOT s = ANY(scopes))
WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s NOT IN ('org.collections', 'user.profile'))
WHERE client_id = 'jighub-terminal';
