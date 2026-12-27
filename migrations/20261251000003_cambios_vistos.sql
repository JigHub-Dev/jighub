-- Los cambios @N que una persona dio por vistos al dar por visto un pedido (internal/issues/pedido_visto.go). Es personal y no
-- es una revisión: sobre lo propio no hay visto bueno, pero sí se puede dar por visto. Lo que entra después no tiene fila.
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE change_seen (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL CHECK (tx > 0),
    seen_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id, tx)
);
CREATE INDEX change_seen_project_idx ON change_seen (project_id);
SELECT jighub_rls_aplicar('change_seen', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('change_seen');
DROP TABLE change_seen;
