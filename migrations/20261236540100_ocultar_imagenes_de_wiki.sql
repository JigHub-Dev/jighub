-- +goose Up
-- Las imágenes de la wiki se pueden reportar, ocultar y restaurar: ocultar no borra nada.
-- jighub:compatible: columnas nuevas que admiten NULL y la versión anterior no lee ni escribe.
ALTER TABLE wiki_images ADD COLUMN hidden_at timestamptz;
-- jighub:compatible: columnas nuevas que admiten NULL y la versión anterior no lee ni escribe.
ALTER TABLE wiki_images ADD COLUMN hidden_by uuid; -- sin clave ajena, como paused_by: solo dice quién fue

-- Lo ya exportado lleva la imagen dentro: ocultarla lo caduca.
-- jighub:compatible: el disparador solo escribe en project_exports
CREATE TRIGGER exportacion_proyecto_caduca_oculta AFTER UPDATE OF hidden_at ON wiki_images FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection', 'wiki-image')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;

-- +goose Down
DELETE FROM reports WHERE target_kind = 'wiki-image';
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection'));
DROP TRIGGER exportacion_proyecto_caduca_oculta ON wiki_images;
ALTER TABLE wiki_images DROP COLUMN hidden_by;
ALTER TABLE wiki_images DROP COLUMN hidden_at;
