-- +goose Up
-- Avisos cuando cambia un archivo o una carpeta (internal/pathwatch, docs/diseno/AVISOS-DE-RUTA.md). Solo se añade.
CREATE TABLE path_watches (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    path       text        NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 1024),
    tx         bigint      NOT NULL, -- hasta qué @N del tronco principal ya se miró
    created_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id, path)
);
CREATE INDEX path_watches_user_idx ON path_watches (user_id);
CREATE INDEX path_watches_due_idx ON path_watches (checked_at);
SELECT jighub_rls_aplicar('path_watches', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE path_watches;
