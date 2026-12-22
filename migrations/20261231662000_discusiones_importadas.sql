-- +goose Up
-- jighub:compatible: tablas nuevas; el binario anterior no las lee ni las escribe.
-- Lo que la migración trajo de las discusiones de otro sistema, para que repetirla no duplique
-- (docs/diseno/traer-discusiones.md).
CREATE TABLE discussion_imports (
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    source            text NOT NULL,
    source_number     integer NOT NULL CHECK (source_number > 0),
    -- NULL si aquí se eliminó: no se vuelve a traer.
    discussion_id     uuid REFERENCES discussions (id) ON DELETE SET NULL,
    -- La migración que la creó y la última que la recorrió (sin clave: la fila de una migración puede no seguir).
    created_migration uuid NOT NULL,
    migration_id      uuid NOT NULL,
    -- De esa última: comentarios nuevos y los que quedaron fuera por ocultos o borrados en el origen.
    comments          integer NOT NULL DEFAULT 0,
    omitted           integer NOT NULL DEFAULT 0,
    imported_at       timestamptz NOT NULL DEFAULT now(),
    imported_by       text NOT NULL,
    PRIMARY KEY (project_id, source, source_number)
);
CREATE INDEX discussion_imports_discussion_idx ON discussion_imports (discussion_id);

CREATE TABLE discussion_import_comments (
    project_id        uuid NOT NULL,
    source            text NOT NULL,
    source_number     integer NOT NULL,
    source_comment_id text NOT NULL,
    comment_id        uuid REFERENCES conv_comments (id) ON DELETE SET NULL,
    PRIMARY KEY (project_id, source, source_number, source_comment_id),
    CONSTRAINT discussion_import_comments_fk FOREIGN KEY (project_id, source, source_number)
        REFERENCES discussion_imports (project_id, source, source_number) ON DELETE CASCADE
);
CREATE INDEX discussion_import_comments_comment_idx ON discussion_import_comments (comment_id);

SELECT jighub_rls_aplicar('discussion_imports', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('discussion_import_comments', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('discussion_import_comments');
SELECT jighub_rls_quitar('discussion_imports');
DROP TABLE discussion_import_comments;
DROP TABLE discussion_imports;
