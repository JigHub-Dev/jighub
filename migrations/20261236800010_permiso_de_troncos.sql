-- +goose Up
-- jh puede pedir crear, cerrar y ajustar troncos. Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['project.trunks'] WHERE client_id = 'jighub-terminal' AND NOT 'project.trunks' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.trunks') WHERE client_id = 'jighub-terminal';
