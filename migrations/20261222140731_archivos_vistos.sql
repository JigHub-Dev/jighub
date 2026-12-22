-- +goose Up
-- Archivos vistos por persona en la pestaña Archivos de un cambio (como «Viewed» de GitHub). El estado es por persona,
-- proyecto, @N y ruta; guarda el hash del diff de ese archivo para que un @N (inmutable) no cambie de significado y para que
-- una vista de rangos futura pueda reutilizar lo visto cuando el diff de un archivo sea el mismo. Es personal: nadie más lo ve.
CREATE TABLE file_views (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL CHECK (tx > 0),
    path       text NOT NULL CHECK (path <> '' AND char_length(path) <= 4096),
    diff_hash  text NOT NULL CHECK (diff_hash ~ '^[0-9a-f]{32}$'),
    seen_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id, tx, path)
);

-- +goose Down
DROP TABLE file_views;
