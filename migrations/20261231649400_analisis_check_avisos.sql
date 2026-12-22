-- +goose Up
-- Los informes de análisis pueden contar como check de un @N y avisar de un resultado de seguridad grave nuevo
-- (docs/diseno/RESULTADOS-DE-ANALISIS.md). Solo tablas y una columna nuevas.

-- Quién escribe cada check: 'api' es lo que reporta una CI; 'analysis', lo que jighub calcula de los informes. Ninguno pisa al
-- otro (internal/checks).
-- jighub:compatible: columna nueva con valor por omisión constante; la versión anterior inserta sin nombrarla.
ALTER TABLE change_checks ADD COLUMN source text NOT NULL DEFAULT 'api';

-- Lo que el proyecto pide a sus informes. Sin fila: sin umbrales y con aviso.
CREATE TABLE analysis_settings (
    project_id    uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    gate_severity text        NOT NULL DEFAULT '' CHECK (gate_severity IN ('', 'critical', 'high', 'medium', 'low')),
    gate_coverage smallint    NOT NULL DEFAULT 0 CHECK (gate_coverage BETWEEN 0 AND 100),
    notify        boolean     NOT NULL DEFAULT true,
    gate_all      boolean     NOT NULL DEFAULT false, -- contar todo lo abierto, no solo lo nuevo frente al último verde
    updated_at    timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('analysis_settings', 'project_id', 'projects', 'estricta');

-- Hallazgos graves de los que ya se avisó, por herramienta y huella: otro envío del mismo no avisa otra vez.
CREATE TABLE analysis_alerted (
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tool        text        NOT NULL,
    fingerprint text        NOT NULL,
    rank        smallint    NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, tool, fingerprint)
);
CREATE INDEX analysis_alerted_recientes ON analysis_alerted (project_id, created_at);
SELECT jighub_rls_aplicar('analysis_alerted', 'project_id', 'projects', 'estricta');

-- Como lo demás que sale de un @N (20261231643000): en una fila desligada no se guarda y, al desligar, se borra, también los
-- avisos que hablaban de esos @N. Los ajustes son de personas y se quedan.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_alerted FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_analisis_avisos_desligados() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM analysis_alerted WHERE project_id = NEW.id;
    DELETE FROM notifications WHERE project_id = NEW.id AND kind = 'analisis-grave';
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga igual; no conoce estas tablas ni escribe esos avisos.
CREATE TRIGGER jighub_analisis_avisos_desligados AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name)
    EXECUTE FUNCTION jighub_analisis_avisos_desligados();

-- +goose Down
DROP TRIGGER jighub_analisis_avisos_desligados ON projects;
DROP FUNCTION jighub_analisis_avisos_desligados();
SELECT jighub_rls_quitar('analysis_alerted');
DROP TABLE analysis_alerted;
SELECT jighub_rls_quitar('analysis_settings');
DROP TABLE analysis_settings;
ALTER TABLE change_checks DROP COLUMN source;
