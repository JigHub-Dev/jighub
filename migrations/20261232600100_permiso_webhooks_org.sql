-- +goose Up
-- jh puede pedir el permiso de manejar los webhooks de una organización (org.webhooks).
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.webhooks'] WHERE client_id = 'jighub-terminal' AND NOT 'org.webhooks' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.webhooks') WHERE client_id = 'jighub-terminal';
