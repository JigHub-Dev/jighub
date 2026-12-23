-- +goose Up
-- Más permisos que se pueden marcar al aprobar `jh`: ajustes, estados de CI, renombrar, archivar y exportar. Ningún token ni
-- sesión dados antes los ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY(
    SELECT s FROM unnest(ARRAY['project.settings', 'project.checks', 'project.rename', 'project.archive', 'project.export']) s
    WHERE NOT s = ANY(scopes))
WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s
    WHERE s NOT IN ('project.settings', 'project.checks', 'project.rename', 'project.archive', 'project.export'))
WHERE client_id = 'jighub-terminal';
