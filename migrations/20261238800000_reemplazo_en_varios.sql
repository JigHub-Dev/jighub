-- +goose Up
-- jighub:compatible: una tabla nueva; la versión anterior no la lee ni la escribe.
-- Reemplazo en varios proyectos (docs/diseno/CAMBIOS-EN-LOTE.md): una fila por lote y proyecto, con su propuesta. No guarda lo
-- buscado ni la cuenta que lo pidió: el autor está en cada propuesta.
CREATE TABLE replace_batch_items (
    batch_id   uuid        NOT NULL,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    title      text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    state      text        NOT NULL CHECK (state IN ('proposed', 'empty', 'failed', 'pending')),
    proposal   integer,
    base_tx    bigint      NOT NULL DEFAULT 0 CHECK (base_tx >= 0),
    files      integer     NOT NULL DEFAULT 0 CHECK (files >= 0),
    detail     text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (batch_id, project_id)
);
CREATE INDEX replace_batch_items_project_idx ON replace_batch_items (project_id, created_at DESC);
SELECT jighub_rls_aplicar('replace_batch_items', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('replace_batch_items');
DROP TABLE replace_batch_items;
