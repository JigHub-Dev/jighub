-- +goose Up
-- jh puede pedir los permisos de ver quién puede qué (org.access.read y project.access.read).
UPDATE oauth_apps SET scopes = scopes || ARRAY(
    SELECT s FROM unnest(ARRAY['org.access.read', 'project.access.read']) s WHERE NOT s = ANY(scopes))
WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s NOT IN ('org.access.read', 'project.access.read'))
WHERE client_id = 'jighub-terminal';
