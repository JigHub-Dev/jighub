-- +goose Up
-- Las imágenes de los issues viajan al exportar e importar (internal/issueexport, internal/issueload).
ALTER TABLE issue_file_imports ADD COLUMN images integer NOT NULL DEFAULT 0;
ALTER TABLE issue_file_imports ADD COLUMN images_lost integer NOT NULL DEFAULT 0;

-- El archivo exportado es una copia: quitar una imagen publicada (con su comentario o por moderación) caduca lo exportado.
-- +goose StatementBegin
CREATE FUNCTION jighub_caducar_exportaciones_imagen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE issue_exports SET state = 'expired' WHERE project_id = OLD.project_id AND state IN ('running', 'ready');
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en issue_exports
CREATE TRIGGER exportaciones_caducan AFTER DELETE ON issue_images FOR EACH ROW
    WHEN (OLD.comment_id IS NOT NULL)
    EXECUTE FUNCTION jighub_caducar_exportaciones_imagen();

-- +goose Down
DROP TRIGGER exportaciones_caducan ON issue_images;
DROP FUNCTION jighub_caducar_exportaciones_imagen();
ALTER TABLE issue_file_imports DROP COLUMN images_lost;
ALTER TABLE issue_file_imports DROP COLUMN images;
