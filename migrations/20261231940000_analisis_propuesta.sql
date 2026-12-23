-- +goose Up
-- Informes de análisis sobre una versión de propuesta (docs/diseno/RESULTADOS-DE-ANALISIS.md): lo propuesto no está en
-- ningún @N. Se guarda ya leído y solo lo de los archivos que la versión toca. Tabla nueva: la versión anterior no la conoce.
CREATE TABLE analysis_proposal_report (
    project_id    uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    proposal_id   uuid        NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    rev           integer     NOT NULL CHECK (rev > 0),
    kind          text        NOT NULL CHECK (kind IN ('sarif', 'coverage')),
    tool          text        NOT NULL,
    category      text        NOT NULL DEFAULT '',
    uploaded_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    results       integer     NOT NULL DEFAULT 0, -- resultados, o archivos con cobertura
    omitted       integer     NOT NULL DEFAULT 0, -- lo de fuera de la versión o por encima de los topes
    lines_total   bigint      NOT NULL DEFAULT 0,
    lines_covered bigint      NOT NULL DEFAULT 0,
    bytes         bigint      NOT NULL DEFAULT 0,
    data          jsonb       NOT NULL,
    PRIMARY KEY (proposal_id, rev, kind, tool, category)
);
CREATE INDEX analysis_proposal_report_proyecto ON analysis_proposal_report (project_id, created_at DESC);
SELECT jighub_rls_aplicar('analysis_proposal_report', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE analysis_proposal_report;
