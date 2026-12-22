-- +goose Up
-- Navegación de símbolos. El índice es por versión de archivo, no por @N: (ruta, tx) es una versión inmutable, con tx el @N que
-- la escribió (el mismo que usa path_touch). Para un @N se toma, de cada ruta, su última versión ≤ @N; así no hay que recorrer
-- el árbol ni copiar nada cuando el tronco avanza. Todo se puede borrar y rehacer desde jigd.

-- Una fila por versión indexada (o saltada, con su motivo). Es la marca de «ya está hecho» y guarda las palabras del
-- archivo (identificadores fuera de comentarios y cadenas) para hallar referencias con un índice invertido.
CREATE TABLE symbol_file (
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text    NOT NULL,
    tx         bigint  NOT NULL,
    lang       text    NOT NULL DEFAULT '',
    skip       text    NOT NULL DEFAULT '',
    n_symbols  integer NOT NULL DEFAULT 0,
    words      text[]  NOT NULL DEFAULT '{}',
    indexed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, path, tx)
);
CREATE INDEX symbol_file_words ON symbol_file USING gin (words);

-- Las definiciones de cada versión. name_lower sirve a la búsqueda por prefijo.
CREATE TABLE symbol_def (
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text    NOT NULL,
    tx         bigint  NOT NULL,
    ord        integer NOT NULL,
    name       text    NOT NULL,
    name_lower text    NOT NULL,
    kind       text    NOT NULL,
    lang       text    NOT NULL,
    line       integer NOT NULL,
    col        integer NOT NULL,
    scope      text    NOT NULL DEFAULT '',
    sig        text    NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, path, tx, ord)
);
CREATE INDEX symbol_def_name ON symbol_def (project_id, name, tx);
CREATE INDEX symbol_def_prefix ON symbol_def (project_id, name_lower text_pattern_ops);

-- +goose Down
DROP TABLE symbol_def;
DROP TABLE symbol_file;
