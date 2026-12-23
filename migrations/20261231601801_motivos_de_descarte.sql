-- +goose Up
-- La categoría de un descarte de análisis. Va aparte de analysis_dismissal porque en una instalación nueva esa tabla se crea
-- después (20261231643000) que este número.
CREATE TABLE analysis_dismissal_cause (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tool        text NOT NULL,
    category    text NOT NULL DEFAULT '',
    fingerprint text NOT NULL,
    cause       text NOT NULL CHECK (cause IN ('false_positive', 'wont_fix', 'used_in_tests', 'accepted_risk', 'other')),
    PRIMARY KEY (project_id, tool, category, fingerprint)
);
SELECT jighub_rls_aplicar('analysis_dismissal_cause', 'project_id', 'projects', 'estricta');
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON analysis_dismissal_cause FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- Cae con los descartes al desligar o volver a enlazar, con el rol de quien actualiza la fila.
-- +goose StatementBegin
CREATE FUNCTION jighub_analisis_motivo_desligado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM analysis_dismissal_cause WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga igual; no conoce esta tabla.
CREATE TRIGGER jighub_analisis_motivo_desligado AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name)
    EXECUTE FUNCTION jighub_analisis_motivo_desligado();

-- +goose Down
DROP TRIGGER jighub_analisis_motivo_desligado ON projects;
DROP FUNCTION jighub_analisis_motivo_desligado();
DROP TABLE analysis_dismissal_cause;
