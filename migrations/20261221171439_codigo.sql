-- +goose Up
-- Experiencia de Código: índice de qué @N tocó cada ruta (alimenta «último cambio», historia de archivo, la lista de
-- archivos de la paleta y la autoría por línea) y caché de la autoría por línea. Todo se puede borrar y rehacer desde jigd.

CREATE TABLE path_touch (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text NOT NULL,
    tx         bigint NOT NULL,
    op         text NOT NULL CHECK (op IN ('add', 'modify', 'delete')),
    size       bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, path, tx)
);
CREATE INDEX path_touch_tx ON path_touch (project_id, tx);
CREATE INDEX path_touch_prefix ON path_touch (project_id, path text_pattern_ops);

-- Hasta qué @N está al día path_touch (el índice del tronco y este avanzan por separado).
ALTER TABLE trunk_index_state ADD COLUMN touch_tip bigint NOT NULL DEFAULT 0;

-- Autoría por línea de una versión de un archivo (tx = el @N de la última versión que lo tocó; es inmutable).
-- runs es una lista de tramos {s: primera línea (desde 1), n: cuántas, tx: el @N que las introdujo}.
CREATE TABLE blame_cache (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path        text NOT NULL,
    tx          bigint NOT NULL,
    n_lines     integer NOT NULL,
    runs        jsonb NOT NULL,
    versions    integer NOT NULL,
    truncated   boolean NOT NULL DEFAULT false,
    computed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, path, tx)
);

-- +goose Down
DROP TABLE blame_cache;
ALTER TABLE trunk_index_state DROP COLUMN touch_tip;
DROP TABLE path_touch;
