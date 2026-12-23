-- +goose Up
-- Lo que un proyecto pide a los informes de una versión de propuesta, por herramienta (docs/diseno/RESULTADOS-DE-ANALISIS.md):
-- sin resultados nuevos de un nivel, o un mínimo de cobertura de las líneas cambiadas. Sin filas no se pide nada, y ninguna
-- bloquea la unión hasta que una persona que mantenga el proyecto marca `blocks`. Solo una tabla nueva.
CREATE TABLE analysis_threshold (
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind         text        NOT NULL CHECK (kind IN ('findings', 'coverage')),
    tool         text        NOT NULL DEFAULT '', -- vacío: cualquiera
    level        text        NOT NULL DEFAULT '' CHECK (level IN ('', 'error', 'warning', 'note')),
    min_coverage smallint    NOT NULL DEFAULT 0 CHECK (min_coverage BETWEEN 0 AND 100),
    blocks       boolean     NOT NULL DEFAULT false,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, kind, tool),
    CHECK ((kind = 'findings' AND level <> '' AND min_coverage = 0) OR (kind = 'coverage' AND level = '' AND min_coverage > 0))
);
SELECT jighub_rls_aplicar('analysis_threshold', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('analysis_threshold');
DROP TABLE analysis_threshold;
