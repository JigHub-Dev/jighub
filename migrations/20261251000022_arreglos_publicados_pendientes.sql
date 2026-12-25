-- +goose Up
-- El tramo que estrena una versión, mientras no se haya leído a quién contar que su arreglo salió (internal/relwatch). Leído,
-- se cambia por un apunte por persona en release_notices_pending. Todo se añade.
CREATE TABLE release_fixes_pending (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tag        text        NOT NULL,
    after_tx   bigint      NOT NULL,
    to_tx      bigint      NOT NULL,
    prerelease boolean     NOT NULL,
    author     text        NOT NULL, -- quien publicó: no se le avisa
    created_at timestamptz NOT NULL DEFAULT now(),
    tried_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, tag)
);
CREATE INDEX release_fixes_pending_due_idx ON release_fixes_pending (tried_at);
SELECT jighub_rls_aplicar('release_fixes_pending', 'project_id', 'projects', 'estricta');
