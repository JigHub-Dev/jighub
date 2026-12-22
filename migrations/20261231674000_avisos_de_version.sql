-- +goose Up
-- Avisos de versión nueva y de marcador movido (internal/relwatch, docs/diseno/AVISOS-DE-VERSION.md). Todo se añade.
CREATE TABLE release_watches (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    marker     text        NOT NULL CHECK (octet_length(marker) <= 400), -- '' son las versiones nuevas
    tx         bigint      NOT NULL DEFAULT 0, -- dónde apuntaba el marcador al último aviso
    checked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id, marker)
);
CREATE INDEX release_watches_user_idx ON release_watches (user_id);
CREATE INDEX release_watches_due_idx ON release_watches (checked_at) WHERE marker <> '';
SELECT jighub_rls_aplicar('release_watches', 'project_id', 'projects', 'estricta');
