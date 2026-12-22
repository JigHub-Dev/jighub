-- +goose Up
-- Los marcadores (P2) ya viven en jig: las etiquetas fijas de las versiones se crean allí (`mark_create`). jighub no guarda copia.
DROP TABLE markers;

-- +goose Down
CREATE TABLE markers (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trunk       text NOT NULL DEFAULT 'principal',
    name        text NOT NULL,
    kind        text NOT NULL DEFAULT 'fixed',
    tx          bigint NOT NULL,
    reason      text NOT NULL DEFAULT '',
    created_by  text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    jig_synced  boolean NOT NULL DEFAULT false,
    deleted_at  timestamptz
);
