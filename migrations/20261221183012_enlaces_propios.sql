-- +goose Up
-- Enlaces propios de jighub entre sujetos (un land con otro land o con un issue): relaciona, arregla o sigue a.
-- Los de jig (follows, fixes, relates del `--follows @N`) no se copian aquí: se leen siempre de la ficha del land.

CREATE TABLE conv_links (
    id                bigserial PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind      text NOT NULL,
    subject_key       text NOT NULL,
    rel               text NOT NULL CHECK (rel IN ('relates', 'fixes', 'follows')),
    target_project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    target_kind       text NOT NULL,
    target_key        text NOT NULL,
    created_by        text NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT conv_links_unique UNIQUE (project_id, subject_kind, subject_key, rel, target_project_id, target_kind, target_key)
);
CREATE INDEX conv_links_target_idx ON conv_links (target_project_id, target_kind, target_key);

-- +goose Down
DROP TABLE conv_links;
