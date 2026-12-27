-- La prueba de un pedido: qué cambia para quien usa el producto, capturas antes y después, un enlace para probar y los @N que
-- demuestra (internal/issues/pedido_prueba.go). Las capturas son archivos de «lo que te dejó». Como el pedido no tiene tabla,
-- se ancla a un issue o a un @N. Cada fila es una versión: manda la última sin quitar.
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE request_proofs (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_number    integer CHECK (issue_number > 0),
    change_tx       bigint CHECK (change_tx > 0),
    rev             integer NOT NULL,
    what            text NOT NULL CHECK (char_length(what) BETWEEN 1 AND 4000),
    try_url         text NOT NULL DEFAULT '' CHECK (char_length(try_url) <= 2000),
    shots           jsonb NOT NULL DEFAULT '[]',
    changes         bigint[] NOT NULL DEFAULT '{}',
    created_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    owner_id        uuid REFERENCES users (id) ON DELETE SET NULL, -- la persona que responde
    created_by_name text NOT NULL,
    agent           boolean NOT NULL DEFAULT false,
    removed_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((issue_number IS NULL) <> (change_tx IS NULL))
);
CREATE INDEX request_proofs_anchor_idx ON request_proofs (project_id, created_at DESC);
CREATE INDEX request_proofs_changes_idx ON request_proofs USING gin (changes);

SELECT jighub_rls_aplicar('request_proofs', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('request_proofs');
DROP TABLE request_proofs;
