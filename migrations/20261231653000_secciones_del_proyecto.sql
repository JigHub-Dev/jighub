-- +goose Up
-- Secciones que un proyecto puede apagar (docs/diseno/secciones-del-proyecto.md). Se guardan al revés (off) para que un
-- proyecto sin ajuste, o leído a mano sin estas columnas, las tenga encendidas. Las discusiones ya tenían discussions_on.
-- Apagar no borra nada.
ALTER TABLE projects
    ADD COLUMN issues_off boolean NOT NULL DEFAULT false,
    ADD COLUMN wiki_off boolean NOT NULL DEFAULT false;

-- Si un asunto (issue, discussion, wiki) es de una sección encendida. Cualquier otro tipo, o sin proyecto, da verdadero.
-- +goose StatementBegin
CREATE FUNCTION jighub_asunto_abierto(proyecto uuid, tipo text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = proyecto AND (
        (p.issues_off AND tipo = 'issue') OR (p.wiki_off AND tipo = 'wiki') OR (NOT p.discussions_on AND tipo = 'discussion')))
$$;
-- +goose StatementEnd

-- Lo mismo para un aviso que solo trae la dirección de jighub a la que lleva (notifications.href).
-- +goose StatementBegin
CREATE FUNCTION jighub_enlace_abierto(proyecto uuid, enlace text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT jighub_asunto_abierto(proyecto, CASE
        WHEN enlace ~ '^/[^/]+/[^/]+/(issues|hitos|preguntas|filtros)([/?#]|$)' THEN 'issue'
        WHEN enlace ~ '^/[^/]+/[^/]+/discusiones([/?#]|$)' THEN 'discussion'
        WHEN enlace ~ '^/[^/]+/[^/]+/wiki([/?#]|$)' THEN 'wiki' END)
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION jighub_enlace_abierto(uuid, text);
DROP FUNCTION jighub_asunto_abierto(uuid, text);
ALTER TABLE projects DROP COLUMN wiki_off, DROP COLUMN issues_off;
