-- +goose Up
-- Búsqueda de texto exacto y expresiones regulares sobre el árbol de un @N. El índice es por contenido: la clave es el hash
-- que `tree` de jig da por archivo, así un archivo que no cambió entre dos @N se indexa una sola vez. Todo se puede borrar y
-- rehacer desde jigd.

-- pg_trgm se instala una sola vez por base, en `public`, y los objetos que lo usan lo nombran con esquema: las pruebas migran
-- cada una en su propio esquema y no deben llevarse la extensión al borrarlo. El cierre consultivo evita la carrera entre dos
-- procesos (o paquetes de prueba en paralelo) que migran a la vez: sin él, uno de los dos falla con «ya existe».
SELECT pg_advisory_xact_lock(7240017);
CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;

-- Contenido de los archivos de texto de cada proyecto. Un archivo que no se indexa (binario, minificado, grande) deja la fila
-- sin contenido y con el motivo en `skipped`, para no volver a pedirlo y poder decir cuántos se omitieron.
CREATE TABLE code_file (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    content      text,
    size         bigint NOT NULL,
    skipped      text CHECK (skipped IN ('binario', 'minificado', 'grande')),
    indexed_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, hash),
    CHECK ((content IS NULL) = (skipped IS NOT NULL))
);
CREATE INDEX code_file_trgm ON code_file USING gin (content public.gin_trgm_ops);
CREATE INDEX code_file_seen ON code_file (last_seen_at);

-- Hasta qué @N dejó indexado el trabajo `index_code` (el del tronco; los @N antiguos se indexan al pedirlos).
CREATE TABLE code_index_state (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    files      integer NOT NULL DEFAULT 0,
    omitted    integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE code_index_state;
DROP TABLE code_file;
