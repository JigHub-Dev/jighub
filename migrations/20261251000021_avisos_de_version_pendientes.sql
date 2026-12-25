-- +goose Up
-- Avisos de versión y de arreglo publicados que aún no llegaron: se apuntan antes de mandarlos y se borran al llegar
-- (internal/relwatch). Todo se añade.
CREATE TABLE release_notices_pending (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    subject    text        NOT NULL,
    what       text        NOT NULL, -- el título, sin el nombre del proyecto
    page       text        NOT NULL, -- la ruta dentro del proyecto
    created_at timestamptz NOT NULL DEFAULT now(),
    tried_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id, subject)
);
CREATE INDEX release_notices_pending_due_idx ON release_notices_pending (tried_at);
CREATE INDEX release_notices_pending_project_idx ON release_notices_pending (project_id);
SELECT jighub_rls_aplicar('release_notices_pending', 'project_id', 'projects', 'estricta');
