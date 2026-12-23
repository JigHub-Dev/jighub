-- +goose Up
-- La evolución de una búsqueda guardada: cuántas coincidencias tiene en cada proyecto a lo largo de sus @N, una meta opcional y
-- la muestra hacia atrás pendiente (internal/searchwatch/evolucion.go, docs/diseno/BUSQUEDAS-GUARDADAS.md). Solo se añade.
-- jighub:compatible: columnas nuevas con valor por omisión o nulas; el binario anterior las ignora.
ALTER TABLE code_searches
    ADD COLUMN goal         integer     CHECK (goal >= 0), -- líneas a las que se quiere llegar; nula sin meta
    ADD COLUMN sample       bigint[]    NOT NULL DEFAULT '{}', -- @N anteriores que faltan por contar
    ADD COLUMN sample_until timestamptz; -- pasada esa hora la muestra pendiente se abandona

-- Si del @N de la fila ya se anotó el recuento; las de antes se vuelven a mirar una vez para anotarlo.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior la ignora.
ALTER TABLE code_search_state ADD COLUMN counted boolean NOT NULL DEFAULT false;

-- El primer recuento de cada proyecto y cada cambio. Solo cifras: ni rutas ni texto.
CREATE TABLE code_search_counts (
    search_id  uuid        NOT NULL REFERENCES code_searches (id) ON DELETE CASCADE,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint      NOT NULL,
    lines      integer     NOT NULL,
    files      integer     NOT NULL,
    partial    boolean     NOT NULL DEFAULT false, -- al menos tantas: tope de líneas o archivos sin índice
    at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (search_id, project_id, tx)
);
CREATE INDEX code_search_counts_project_idx ON code_search_counts (project_id);
SELECT jighub_rls_aplicar('code_search_counts', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE code_search_counts;
ALTER TABLE code_search_state DROP COLUMN counted;
ALTER TABLE code_searches DROP COLUMN goal, DROP COLUMN sample, DROP COLUMN sample_until;
