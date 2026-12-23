-- +goose Up
-- Resultados de pruebas (internal/testresults, docs/diseno/RESULTADOS-DE-ANALISIS.md): los informes JUnit que jighub recibe
-- sobre un @N o sobre una versión de propuesta. Solo tablas nuevas. El archivo enviado no se guarda. Cada envío se conserva
-- (hasta los topes de internal/testresults): comparar envíos del mismo contenido es lo que dice qué prueba es inestable.
CREATE TABLE test_report (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx          bigint      NOT NULL DEFAULT 0 CHECK (tx >= 0),
    proposal_id uuid        REFERENCES proposals (id) ON DELETE CASCADE,
    rev         integer     NOT NULL DEFAULT 0,
    category    text        NOT NULL DEFAULT '',
    uploaded_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    tests       integer     NOT NULL DEFAULT 0,
    failed      integer     NOT NULL DEFAULT 0, -- fallos y errores
    skipped     integer     NOT NULL DEFAULT 0,
    duration_ms bigint      NOT NULL DEFAULT 0,
    stored      integer     NOT NULL DEFAULT 0, -- pruebas guardadas
    omitted     integer     NOT NULL DEFAULT 0, -- las que no cupieron en el tope
    bytes       bigint      NOT NULL DEFAULT 0,
    CHECK (tx > 0 AND proposal_id IS NULL AND rev = 0 OR tx = 0 AND proposal_id IS NOT NULL AND rev > 0)
);
CREATE INDEX test_report_destino ON test_report (project_id, tx, proposal_id, rev);
CREATE INDEX test_report_recientes ON test_report (project_id, created_at DESC);
SELECT jighub_rls_aplicar('test_report', 'project_id', 'projects', 'estricta');

-- status, de lo peor a lo mejor: 0 falló, 1 error, 2 inestable (falló y pasó al repetirla), 3 saltada, 4 pasó.
CREATE TABLE test_case (
    report_id   uuid     NOT NULL REFERENCES test_report (id) ON DELETE CASCADE,
    project_id  uuid     NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    n           integer  NOT NULL,
    key         text     NOT NULL, -- la misma prueba entre envíos: huella de suite, clase y nombre
    suite       text     NOT NULL DEFAULT '',
    class       text     NOT NULL DEFAULT '',
    name        text     NOT NULL DEFAULT '',
    status      smallint NOT NULL CHECK (status BETWEEN 0 AND 4),
    duration_ms bigint   NOT NULL DEFAULT 0,
    path        text     NOT NULL DEFAULT '',
    line        integer  NOT NULL DEFAULT 0,
    message     text     NOT NULL DEFAULT '',
    detail      text     NOT NULL DEFAULT '',
    PRIMARY KEY (report_id, n)
);
CREATE INDEX test_case_estado ON test_case (report_id, status);
CREATE INDEX test_case_identidad ON test_case (project_id, key);
SELECT jighub_rls_aplicar('test_case', 'project_id', 'projects', 'estricta');

-- Como los informes de análisis: desligado no se guarda nada, y al desligar se borra lo de sus @N.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON test_report FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON test_case FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_pruebas_desligado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM test_report WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga igual; no conoce estas tablas.
CREATE TRIGGER jighub_pruebas_desligado AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name)
    EXECUTE FUNCTION jighub_pruebas_desligado();

-- +goose Down
DROP TRIGGER jighub_pruebas_desligado ON projects;
DROP FUNCTION jighub_pruebas_desligado();
SELECT jighub_rls_quitar('test_case');
DROP TABLE test_case;
SELECT jighub_rls_quitar('test_report');
DROP TABLE test_report;
