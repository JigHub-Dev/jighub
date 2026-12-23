-- +goose Up
-- Encender un sitio lo da el permiso de publicar (project.visibility): project.site deja de ser un permiso de `jh`.
-- jighub:compatible: solo quita un alcance que ya no se concede
UPDATE oauth_apps SET scopes = array_remove(scopes, 'project.site') WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = scopes || 'project.site'::text WHERE client_id = 'jighub-terminal' AND NOT 'project.site' = ANY(scopes);
