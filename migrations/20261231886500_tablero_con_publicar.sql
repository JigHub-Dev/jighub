-- +goose Up
-- Hacer público un tablero lo da el permiso de publicar (project.visibility): org.board.publish deja de ser un permiso de `jh`.
-- jighub:compatible: solo quita un alcance que ya no se concede
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.board.publish') WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = scopes || 'org.board.publish'::text WHERE client_id = 'jighub-terminal' AND NOT 'org.board.publish' = ANY(scopes);
