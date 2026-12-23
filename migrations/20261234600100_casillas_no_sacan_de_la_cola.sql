-- Marcar una casilla de la descripción (los criterios de aceptación) no cambia lo que dice el issue, así que no debe sacarlo de
-- la cola: el disparador deja de saltar cuando lo único distinto son las casillas. La función es la de siempre.
-- jighub:compatible: mismo efecto salvo al marcar casillas; la versión anterior no nota la diferencia.
-- +goose Up
DROP TRIGGER jighub_cola_descripcion ON conv_comments;
CREATE TRIGGER jighub_cola_descripcion AFTER INSERT ON conv_comments FOR EACH ROW
    WHEN (NEW.role = 'description' AND NEW.subject_kind = 'issue')
    EXECUTE FUNCTION jighub_cola_descripcion();
CREATE TRIGGER jighub_cola_descripcion_editada AFTER UPDATE OF body ON conv_comments FOR EACH ROW
    WHEN (NEW.role = 'description' AND NEW.subject_kind = 'issue'
        AND replace(replace(OLD.body, '[x]', '[ ]'), '[X]', '[ ]') IS DISTINCT FROM replace(replace(NEW.body, '[x]', '[ ]'), '[X]', '[ ]'))
    EXECUTE FUNCTION jighub_cola_descripcion();

-- +goose Down
DROP TRIGGER jighub_cola_descripcion_editada ON conv_comments;
DROP TRIGGER jighub_cola_descripcion ON conv_comments;
CREATE TRIGGER jighub_cola_descripcion AFTER INSERT OR UPDATE OF body ON conv_comments FOR EACH ROW
    WHEN (NEW.role = 'description' AND NEW.subject_kind = 'issue')
    EXECUTE FUNCTION jighub_cola_descripcion();
