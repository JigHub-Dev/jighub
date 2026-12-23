-- +goose Up
-- El archivo exportado de un proyecto lleva desde ahora las notas de los incidentes y la portada
-- (internal/projectexport, otros.go): eliminar cualquiera de ellas caduca lo exportado. Los marcadores los guarda jig.
-- jighub:compatible: el disparador solo marca como caducadas exportaciones; no rechaza escrituras
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON incident_notes FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();
-- jighub:compatible: el disparador solo marca como caducadas exportaciones; no rechaza escrituras
CREATE TRIGGER exportacion_proyecto_caduca AFTER DELETE ON project_covers FOR EACH ROW
    EXECUTE FUNCTION jighub_caducar_exportacion_de_proyecto();

-- +goose Down
DROP TRIGGER exportacion_proyecto_caduca ON project_covers;
DROP TRIGGER exportacion_proyecto_caduca ON incident_notes;
