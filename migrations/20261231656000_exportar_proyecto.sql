-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- Exportar un proyecto entero a un zip (internal/projectexport). La fila es de quien lo pidió y el archivo, temporal: vive en
-- JIGHUB_DATA_DIR/exportaciones/proyecto/<id>.zip hasta expires_at. refs son los otros proyectos que el archivo nombra: quien
-- descarga tiene que seguir leyéndolos. notes es lo que se recortó, para decirlo en la página.
CREATE TABLE project_exports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'ready', 'failed', 'expired')),
    error        text NOT NULL DEFAULT '',
    bytes        bigint NOT NULL DEFAULT 0,
    notes        text[] NOT NULL DEFAULT '{}',
    refs         uuid[] NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    expires_at   timestamptz NOT NULL
);
-- Uno en preparación por proyecto.
CREATE UNIQUE INDEX project_exports_live_key ON project_exports (project_id) WHERE state IN ('queued', 'running');
CREATE INDEX project_exports_project_idx ON project_exports (project_id, requested_by, created_at DESC);
CREATE INDEX project_exports_requester_idx ON project_exports (requested_by);
SELECT jighub_rls_aplicar('project_exports', 'project_id', 'projects', 'estricta');

-- El archivo es una copia. Borrar, ocultar o eliminar para siempre algo del proyecto caduca lo exportado (también lo que se está
-- preparando, que pudo leerlo antes): no se descarga y el barrido borra el archivo.
-- +goose StatementBegin
CREATE FUNCTION jighub_caducar_exportacion_de_proyecto() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    proyecto uuid;
BEGIN
    IF TG_TABLE_NAME = 'conv_revisions' THEN
        SELECT project_id INTO proyecto FROM conv_comments WHERE id = NEW.comment_id;
    ELSIF TG_TABLE_NAME = 'proposal_changes' THEN
        SELECT p.project_id INTO proyecto FROM proposal_revisions r JOIN proposals p ON p.id = r.proposal_id WHERE r.id = NEW.revision_id;
    ELSIF TG_TABLE_NAME = 'release_attachments' THEN
        SELECT project_id INTO proyecto FROM releases WHERE id = OLD.release_id;
    ELSIF TG_OP = 'DELETE' THEN -- imágenes de issues y de la wiki, y versiones
        proyecto := OLD.project_id;
    ELSE
        proyecto := NEW.project_id;
    END IF;
    UPDATE project_exports SET state = 'expired' WHERE project_id = proyecto AND state IN ('running', 'ready');
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF deleted_at, purged_at, author_name ON conv_comments FOR EACH ROW
    WHEN (OLD.deleted_at IS DISTINCT FROM NEW.deleted_at OR OLD.purged_at IS DISTINCT FROM NEW.purged_at
          OR OLD.author_name IS DISTINCT FROM NEW.author_name)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER INSERT ON conv_moderation FOR EACH ROW
    WHEN (NEW.kind = 'hidden')
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF data ON conv_events FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF purged_at ON conv_revisions FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF purged_bytes ON proposal_changes FOR EACH ROW
    WHEN (NEW.purged_bytes IS NOT NULL AND OLD.purged_bytes IS NULL)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF deleted_at ON wiki_pages FOR EACH ROW
    WHEN (OLD.deleted_at IS DISTINCT FROM NEW.deleted_at)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON wiki_images FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON releases FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON release_attachments FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- jighub:compatible: el disparador solo escribe en la tabla nueva
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON issue_images FOR EACH ROW
    WHEN (OLD.comment_id IS NOT NULL)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- +goose Down
DROP TRIGGER exportacion_proyecto_caduca ON issue_images;
DROP TRIGGER exportacion_proyecto_caduca ON release_attachments;
DROP TRIGGER exportacion_proyecto_caduca ON releases;
DROP TRIGGER exportacion_proyecto_caduca ON wiki_images;
DROP TRIGGER exportacion_proyecto_caduca ON wiki_pages;
DROP TRIGGER exportacion_proyecto_caduca ON proposal_changes;
DROP TRIGGER exportacion_proyecto_caduca ON conv_revisions;
DROP TRIGGER exportacion_proyecto_caduca ON conv_events;
DROP TRIGGER exportacion_proyecto_caduca ON conv_moderation;
DROP TRIGGER exportacion_proyecto_caduca ON conv_comments;
DROP FUNCTION jighub_caducar_exportacion_de_proyecto();
DROP TABLE project_exports;
