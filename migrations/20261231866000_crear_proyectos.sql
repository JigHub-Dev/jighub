-- +goose Up
-- `project.create` (crear un proyecto nuevo y vacío) se puede marcar al aprobar `jh`. Ningún token ni sesión dados antes lo
-- ganan: lo de una sesión se cruza con lo que se concedió al aprobarla.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = array_append(scopes, 'project.create') WHERE client_id = 'jighub-terminal' AND NOT 'project.create' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.create') WHERE client_id = 'jighub-terminal';
