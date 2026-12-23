-- +goose Up
-- Avisos cuando cambia una función o unas líneas (internal/pathwatch, docs/diseno/AVISOS-DE-CODIGO.md). Solo se añade.
CREATE TABLE code_watches (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    path       text        NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 1024),
    symbol     text        NOT NULL DEFAULT '', -- el nombre de la función o el tipo; vacío: se siguen líneas
    scope      text        NOT NULL DEFAULT '',
    from_line  integer     NOT NULL,            -- dónde se vio por última vez
    to_line    integer     NOT NULL,
    lost       boolean     NOT NULL DEFAULT false, -- no se pudo seguir: se avisa por cualquier cambio del archivo
    tx         bigint      NOT NULL,            -- hasta qué @N del tronco principal ya se miró
    created_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX code_watches_project_idx ON code_watches (project_id, user_id);
CREATE INDEX code_watches_user_idx ON code_watches (user_id);
CREATE INDEX code_watches_due_idx ON code_watches (checked_at);
SELECT jighub_rls_aplicar('code_watches', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE code_watches;
