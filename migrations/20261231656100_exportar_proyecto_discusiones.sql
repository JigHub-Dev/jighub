-- +goose Up
-- La exportación de un proyecto lleva sus discusiones: ocultar o eliminar una caduca el archivo, como lo demás
-- (20261231656000; sus comentarios ya lo caducan).

-- jighub:compatible: el disparador solo escribe en project_exports
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF hidden, author_name ON discussions FOR EACH ROW
    WHEN ((NEW.hidden AND NOT OLD.hidden) OR OLD.author_name IS DISTINCT FROM NEW.author_name)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo escribe en project_exports
CREATE TRIGGER exportacion_proyecto_caduca_borrado AFTER DELETE ON discussions FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- +goose Down
DROP TRIGGER exportacion_proyecto_caduca_borrado ON discussions;
DROP TRIGGER exportacion_proyecto_caduca ON discussions;
