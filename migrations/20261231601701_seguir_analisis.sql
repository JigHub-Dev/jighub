-- +goose Up
-- Quién pidió que le avisen cuando baja la cobertura o aparecen errores nuevos en un proyecto
-- (docs/diseno/RESULTADOS-DE-ANALISIS.md). Sin fila no se avisa. Solo una tabla nueva.
CREATE TABLE analysis_follow (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);
SELECT jighub_rls_aplicar('analysis_follow', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('analysis_follow');
DROP TABLE analysis_follow;
