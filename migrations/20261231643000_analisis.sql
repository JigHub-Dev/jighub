-- +goose Up
-- Resultados de análisis de código (docs/diseno/RESULTADOS-DE-ANALISIS.md): los informes SARIF y de cobertura que jighub
-- recibe sobre un @N. Solo tablas nuevas: la versión anterior no las conoce. El archivo enviado no se guarda.

-- Un informe por (@N, clase, herramienta, categoría). Vigente es el del @N más alto de cada herramienta y categoría.
CREATE TABLE analysis_report (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx            bigint      NOT NULL CHECK (tx > 0),
    kind          text        NOT NULL CHECK (kind IN ('sarif', 'coverage')),
    tool          text        NOT NULL, -- la herramienta del SARIF, o el formato de cobertura
    category      text        NOT NULL DEFAULT '',
    uploaded_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    results       integer     NOT NULL DEFAULT 0, -- resultados guardados, o archivos con cobertura
    omitted       integer     NOT NULL DEFAULT 0, -- lo que no cupo en los topes o no traía una ruta del proyecto
    unplaced      integer     NOT NULL DEFAULT 0, -- resultados guardados sin ruta
    lines_total   bigint      NOT NULL DEFAULT 0,
    lines_covered bigint      NOT NULL DEFAULT 0,
    bytes         bigint      NOT NULL DEFAULT 0, -- lo que ocupa, para el tope del proyecto
    UNIQUE (project_id, tx, kind, tool, category)
);
CREATE INDEX analysis_report_vigente ON analysis_report (project_id, kind, tool, category, tx DESC, created_at DESC);
SELECT jighub_rls_aplicar('analysis_report', 'project_id', 'projects', 'estricta');

-- rank ordena lo más grave primero (0); line 0 es «el archivo entero» y path vacío, «sin archivo».
CREATE TABLE analysis_finding (
    id          uuid     PRIMARY KEY DEFAULT gen_random_uuid(),
    report_id   uuid     NOT NULL REFERENCES analysis_report (id) ON DELETE CASCADE,
    project_id  uuid     NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    rank        smallint NOT NULL,
    fingerprint text     NOT NULL,
    rule_id     text     NOT NULL DEFAULT '',
    rule_name   text     NOT NULL DEFAULT '',
    help        text     NOT NULL DEFAULT '',
    help_url    text     NOT NULL DEFAULT '',
    level       text     NOT NULL CHECK (level IN ('error', 'warning', 'note', 'none')),
    severity    text     NOT NULL DEFAULT '' CHECK (severity IN ('critical', 'high', 'medium', 'low', '')),
    security    boolean  NOT NULL DEFAULT false,
    path        text     NOT NULL DEFAULT '',
    line        integer  NOT NULL DEFAULT 0,
    end_line    integer  NOT NULL DEFAULT 0,
    message     text     NOT NULL
);
CREATE INDEX analysis_finding_orden ON analysis_finding (report_id, rank, path, line, id);
CREATE INDEX analysis_finding_ruta ON analysis_finding (project_id, path, report_id);
SELECT jighub_rls_aplicar('analysis_finding', 'project_id', 'projects', 'estricta');

-- Lo cubierto de un archivo: tramos de líneas como pares [desde, hasta, desde, hasta...].
CREATE TABLE analysis_coverage (
    report_id     uuid      NOT NULL REFERENCES analysis_report (id) ON DELETE CASCADE,
    project_id    uuid      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path          text      NOT NULL,
    lines_total   integer   NOT NULL,
    lines_covered integer   NOT NULL,
    hit           integer[] NOT NULL DEFAULT '{}',
    miss          integer[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (report_id, path)
);
CREATE INDEX analysis_coverage_ruta ON analysis_coverage (project_id, path);
SELECT jighub_rls_aplicar('analysis_coverage', 'project_id', 'projects', 'estricta');

-- Un descarte vale para los siguientes envíos de la misma herramienta y categoría: se recuerda por huella.
CREATE TABLE analysis_dismissal (
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tool         text        NOT NULL,
    category     text        NOT NULL DEFAULT '',
    fingerprint  text        NOT NULL,
    reason       text        NOT NULL CHECK (reason <> ''),
    dismissed_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    dismissed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, tool, category, fingerprint)
);
SELECT jighub_rls_aplicar('analysis_dismissal', 'project_id', 'projects', 'estricta');

-- Todo cuelga de un @N de jig: como en 20261231452500, una fila desligada no guarda nada y, al desligar o volver a enlazar,
-- se borra lo que había (esos @N ya son de otro). Salir de la duda no borra: es el mismo proyecto y nada de esto se rehace.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_report FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_finding FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_coverage FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_dismissal FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- Corre con el rol y el contexto de quien actualiza la fila. Los resultados y la cobertura caen con su informe.
-- +goose StatementBegin
CREATE FUNCTION jighub_analisis_desligado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM analysis_report WHERE project_id = NEW.id;
    DELETE FROM analysis_dismissal WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga igual; no conoce estas tablas.
CREATE TRIGGER jighub_analisis_desligado AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name)
    EXECUTE FUNCTION jighub_analisis_desligado();

-- +goose Down
DROP TRIGGER jighub_analisis_desligado ON projects;
DROP FUNCTION jighub_analisis_desligado();
SELECT jighub_rls_quitar('analysis_dismissal');
DROP TABLE analysis_dismissal;
SELECT jighub_rls_quitar('analysis_coverage');
DROP TABLE analysis_coverage;
SELECT jighub_rls_quitar('analysis_finding');
DROP TABLE analysis_finding;
SELECT jighub_rls_quitar('analysis_report');
DROP TABLE analysis_report;
