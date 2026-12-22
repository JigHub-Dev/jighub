-- +goose Up
-- Exportar los issues de un proyecto a un archivo (internal/issueexport). La fila es de quien lo pidió y el archivo, temporal:
-- vive en JIGHUB_DATA_DIR/exportaciones/<id>.zip hasta expires_at. refs son los otros proyectos que el archivo nombra: quien
-- descarga tiene que seguir leyéndolos.
CREATE TABLE issue_exports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'ready', 'failed', 'expired')),
    error        text NOT NULL DEFAULT '',
    bytes        bigint NOT NULL DEFAULT 0,
    issues       integer NOT NULL DEFAULT 0,
    comments     integer NOT NULL DEFAULT 0,
    refs         uuid[] NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    expires_at   timestamptz NOT NULL
);
-- Uno en preparación por proyecto.
CREATE UNIQUE INDEX issue_exports_live_key ON issue_exports (project_id) WHERE state IN ('queued', 'running');
CREATE INDEX issue_exports_project_idx ON issue_exports (project_id, requested_by, created_at DESC);
SELECT jighub_rls_aplicar('issue_exports', 'project_id', 'projects', 'estricta');

-- El archivo es una copia del texto. Borrar, ocultar o eliminar para siempre algo de un issue caduca lo exportado de ese
-- proyecto (también lo que se está preparando, que pudo leerlo antes): no se descarga y el barrido borra el archivo.
-- +goose StatementBegin
CREATE FUNCTION jighub_caducar_exportaciones() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    proyecto uuid;
BEGIN
    IF TG_TABLE_NAME = 'conv_revisions' THEN
        SELECT project_id INTO proyecto FROM conv_comments WHERE id = NEW.comment_id AND subject_kind = 'issue';
    ELSE
        proyecto := NEW.project_id;
    END IF;
    UPDATE issue_exports SET state = 'expired' WHERE project_id = proyecto AND state IN ('running', 'ready');
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportaciones_caducan AFTER UPDATE OF deleted_at, purged_at, author_name ON conv_comments FOR EACH ROW
    WHEN (NEW.subject_kind = 'issue' AND (OLD.deleted_at IS DISTINCT FROM NEW.deleted_at OR OLD.purged_at IS DISTINCT FROM NEW.purged_at
          OR OLD.author_name IS DISTINCT FROM NEW.author_name))
    EXECUTE FUNCTION jighub_caducar_exportaciones();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportaciones_caducan AFTER INSERT ON conv_moderation FOR EACH ROW
    WHEN (NEW.subject_kind = 'issue' AND NEW.kind = 'hidden')
    EXECUTE FUNCTION jighub_caducar_exportaciones();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportaciones_caducan AFTER UPDATE OF data ON conv_events FOR EACH ROW
    WHEN (NEW.subject_kind = 'issue')
    EXECUTE FUNCTION jighub_caducar_exportaciones();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportaciones_caducan AFTER UPDATE OF purged_at ON conv_revisions FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportaciones();

-- +goose Down
DROP TRIGGER exportaciones_caducan ON conv_revisions;
DROP TRIGGER exportaciones_caducan ON conv_events;
DROP TRIGGER exportaciones_caducan ON conv_moderation;
DROP TRIGGER exportaciones_caducan ON conv_comments;
DROP FUNCTION jighub_caducar_exportaciones();
DROP TABLE issue_exports;
