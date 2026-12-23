-- +goose Up
-- jh puede pedir el permiso de salir de un proyecto (project.leave). Ninguna sesión ni token de antes lo gana.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['project.leave'] WHERE client_id = 'jighub-terminal' AND NOT 'project.leave' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.leave') WHERE client_id = 'jighub-terminal';
