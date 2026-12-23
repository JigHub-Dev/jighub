-- +goose Up
-- El archivo exportado de un proyecto lleva desde ahora las revisiones de cada cambio y su registro (internal/projectexport,
-- cambios.go): eliminar el texto de una revisión o rehacer el motivo de un cambio (un título eliminado) caduca lo exportado,
-- como ya pasa con los comentarios.
-- jighub:compatible: el disparador solo marca como caducadas exportaciones; no rechaza escrituras
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF body_purged_at, resolution_purged_at, reviewer_name ON land_reviews FOR EACH ROW
    WHEN (OLD.body_purged_at IS DISTINCT FROM NEW.body_purged_at OR OLD.resolution_purged_at IS DISTINCT FROM NEW.resolution_purged_at
          OR OLD.reviewer_name IS DISTINCT FROM NEW.reviewer_name)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo marca como caducadas exportaciones; no rechaza escrituras
CREATE TRIGGER exportacion_proyecto_caduca AFTER UPDATE OF motive ON trunk_index FOR EACH ROW
    WHEN (OLD.motive IS DISTINCT FROM NEW.motive)
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- +goose Down
DROP TRIGGER exportacion_proyecto_caduca ON trunk_index;
DROP TRIGGER exportacion_proyecto_caduca ON land_reviews;
