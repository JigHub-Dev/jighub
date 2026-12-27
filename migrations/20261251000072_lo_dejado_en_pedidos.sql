-- Lo que un agente deja en su pedido al terminar: texto, tablas, capturas y archivos (internal/issues/pedido_dejado.go).
-- El pedido no tiene tabla propia: se ancla al número de un issue o a un @N del pedido automático. Cambiar guarda otra
-- versión; quitar de un agente marca removed_at (se puede volver a poner) y quitar de una persona borra.
-- jighub:compatible: tablas nuevas; la versión anterior no las lee ni las escribe.
-- +goose Up
CREATE TABLE request_files (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_number    integer CHECK (issue_number > 0),
    change_tx       bigint CHECK (change_tx > 0),
    name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 128),
    rev             integer NOT NULL DEFAULT 1,
    bytes           bigint NOT NULL,
    created_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    owner_id        uuid REFERENCES users (id) ON DELETE SET NULL, -- la persona que responde
    created_by_name text NOT NULL,
    agent           boolean NOT NULL DEFAULT false,
    removed_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((issue_number IS NULL) <> (change_tx IS NULL))
);
CREATE UNIQUE INDEX request_files_name_idx ON request_files (project_id, COALESCE(issue_number, 0), COALESCE(change_tx, 0), lower(name));

CREATE TABLE request_file_versions (
    file_id    uuid NOT NULL REFERENCES request_files (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    rev        integer NOT NULL,
    data       bytea NOT NULL,
    by_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    by_name    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (file_id, rev)
);
CREATE INDEX request_file_versions_project_idx ON request_file_versions (project_id);

SELECT jighub_rls_aplicar('request_files', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('request_file_versions', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('request_file_versions');
SELECT jighub_rls_quitar('request_files');
DROP TABLE request_file_versions;
DROP TABLE request_files;
