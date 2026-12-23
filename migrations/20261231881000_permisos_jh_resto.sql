-- +goose Up
-- El resto de permisos de trabajo que se pueden marcar al aprobar `jh`: tareas, sitios, tableros públicos, despliegues,
-- organización, issues en archivo y cuenta propia. Ningún token ni sesión dados antes los ganan.
-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY(
    SELECT s FROM unnest(ARRAY['project.tasks.run', 'project.site', 'org.board.publish', 'project.deploy', 'org.read', 'org.project.create',
        'issues.export', 'issues.import', 'user.notifications', 'user.community', 'user.snippets']) s
    WHERE NOT s = ANY(scopes))
WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s
    WHERE s NOT IN ('project.tasks.run', 'project.site', 'org.board.publish', 'project.deploy', 'org.read', 'org.project.create',
        'issues.export', 'issues.import', 'user.notifications', 'user.community', 'user.snippets'))
WHERE client_id = 'jighub-terminal';
