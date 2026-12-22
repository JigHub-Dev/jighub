-- +goose Up
-- El programa de terminal de jighub (docs/diseno/TERMINAL.md): un cliente propio más, público y sin direcciones de retorno. Entra
-- con el código de dispositivo y recibe tokens de la API. Lo que cada sesión puede lo marca la persona al aprobarla.
INSERT INTO oauth_apps (client_id, name, builtin, confidential, redirect_uris, scopes) VALUES
    ('jighub-terminal', 'Programa de terminal de jighub', true, false, '{}',
     '{project.read,project.comment,project.propose,project.land,project.approve,user.read}');

-- +goose Down
DELETE FROM oauth_apps WHERE client_id = 'jighub-terminal';
