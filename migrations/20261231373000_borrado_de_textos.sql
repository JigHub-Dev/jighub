-- +goose Up
-- Borrado de verdad de texto de la conversación (DECISIONES D25 y D28). Solo añade columnas y un disparador.
-- conv_comments.purged_at: cuándo se vació un comentario borrado. held_bytes: lo que sigue contando en la cuota del proyecto un
-- borrado hasta que se vacía; NULL si no cuenta (se devolvió al borrarlo o se mudó con su copia).
ALTER TABLE conv_comments ADD COLUMN purged_at timestamptz, ADD COLUMN held_bytes integer;

-- Lo que un moderador borró no lo destruye quien lo escribió. deleted_by_author: lo borró quien lo escribió (de un agente,
-- también quien responde por él); NULL (lo borrado antes de esta columna) no consta y se trata como moderación: se guarda.
-- moved_to: el original que dejó un traslado de issue apunta a su copia; no es una eliminación por moderación y al eliminar
-- la copia se elimina también.
ALTER TABLE conv_comments ADD COLUMN deleted_by_author boolean,
    ADD COLUMN moved_to uuid REFERENCES conv_comments (id) ON DELETE SET NULL;
-- jighub:compatible: solo añade un índice; la tabla aún es pequeña
CREATE INDEX conv_comments_trasladado_idx ON conv_comments (moved_to) WHERE moved_to IS NOT NULL;

-- Los traslados ya hechos: el original y su copia comparten papel, autor y fecha de creación (el traslado la conserva).
SELECT set_config('jighub.bypass', 'on', true);
UPDATE conv_comments o SET moved_to = d.id
FROM issue_transfers t, conv_comments d
WHERE o.project_id = t.from_project_id AND o.subject_kind = 'issue' AND o.subject_key = t.from_number::text AND o.deleted_at IS NOT NULL
  AND d.project_id = t.to_project_id AND d.subject_kind = 'issue' AND d.subject_key = t.to_number::text
  AND d.role = o.role AND d.created_at = o.created_at AND d.author_name = o.author_name;
-- jighub:compatible: solo añade un índice; la tabla aún es pequeña
CREATE INDEX conv_comments_sin_purgar_idx ON conv_comments (deleted_at, id) WHERE deleted_at IS NOT NULL AND purged_at IS NULL;

-- Una versión eliminada del historial deja su fila (número, fecha y quién) con el texto vacío. by_id y purged_by_id enlazan
-- los nombres con su cuenta (la baja los anonimiza y distingue una edición ajena); minor: solo marcó o desmarcó casillas.
ALTER TABLE conv_revisions ADD COLUMN purged_at timestamptz, ADD COLUMN purged_by text,
    ADD COLUMN purged_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN minor boolean NOT NULL DEFAULT false;
UPDATE conv_revisions r SET by_id = u.id FROM users u WHERE u.handle = r.by_name;

-- Un reporte nuevo espera a la transacción que esté eliminando ese texto, y ella a él (internal/conv/purga.go, lockReports).
-- Así vale para cualquier vía que cree reportes.
-- +goose StatementBegin
CREATE FUNCTION jighub_reporte_bloquea_texto() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.target_kind IN ('comment', 'discussion') THEN
        PERFORM pg_advisory_xact_lock_shared(hashtextextended(NEW.target_kind || ':' || NEW.target_id, 0));
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER reports_bloquea_texto BEFORE INSERT ON reports FOR EACH ROW EXECUTE FUNCTION jighub_reporte_bloquea_texto();

-- +goose Down
DROP TRIGGER reports_bloquea_texto ON reports;
DROP FUNCTION jighub_reporte_bloquea_texto();
ALTER TABLE conv_revisions DROP COLUMN purged_at, DROP COLUMN purged_by, DROP COLUMN purged_by_id, DROP COLUMN by_id, DROP COLUMN minor;
DROP INDEX conv_comments_sin_purgar_idx;
DROP INDEX conv_comments_trasladado_idx;
ALTER TABLE conv_comments DROP COLUMN purged_at, DROP COLUMN held_bytes, DROP COLUMN deleted_by_author, DROP COLUMN moved_to;
