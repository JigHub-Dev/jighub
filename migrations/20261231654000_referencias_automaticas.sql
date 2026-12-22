-- Referencias automáticas de un proyecto (docs/diseno/referencias-automaticas.md): «JIRA-123» se pinta como enlace a la
-- plantilla de quien administra el proyecto. jighub no pide esas direcciones.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE project_autolinks (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    prefix       text NOT NULL CHECK (char_length(prefix) BETWEEN 2 AND 20),
    url_template text NOT NULL CHECK (char_length(url_template) <= 500 AND url_template ~ '^https?://' AND strpos(url_template, '<num>') > 0),
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, prefix)
);
SELECT jighub_rls_aplicar('project_autolinks', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_autolinks');
DROP TABLE project_autolinks;
