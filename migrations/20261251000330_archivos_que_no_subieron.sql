-- +goose Up
-- Lo que la subida del código dejó fuera (ruta y motivo), según lo manda `jh`: lo enseña la pantalla de la migración. Es texto
-- que manda un cliente: va con tope de filas y, al guardarlo, de longitud.
CREATE TABLE project_upload_excluded (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    total       integer NOT NULL CHECK (total > 0),
    files       jsonb NOT NULL DEFAULT '[]' CHECK (CASE WHEN jsonb_typeof(files) = 'array' THEN jsonb_array_length(files) <= 1000 ELSE false END),
    reported_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_upload_excluded', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_upload_excluded');
DROP TABLE project_upload_excluded;
