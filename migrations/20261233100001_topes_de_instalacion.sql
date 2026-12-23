-- +goose Up
-- Visibilidad máxima de toda la instalación (internal/politica, instance_settings «tope_visibilidad»): ninguna organización la
-- salta. La base la aplica a todo lo que se escriba, venga de donde venga (alta, ajustes, traspaso, copia, importación), y
-- deja el valor en el tope en vez de rechazar: el error claro lo da antes la aplicación. Sin fila no cambia nada.
-- El nombre del disparador empieza por «zz_» para correr después de los que también mueven la visibilidad antes de escribir.

-- +goose StatementBegin
CREATE FUNCTION jighub_tope_instalacion() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    tope text;
BEGIN
    SELECT value INTO tope FROM instance_settings WHERE key = 'tope_visibilidad';
    IF tope IN ('private', 'internal') AND jighub_rango(NEW.visibility) > jighub_rango(tope) THEN
        NEW.visibility := tope;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- Los fragmentos tienen sus propias palabras: con cualquier tope no hay públicos.
-- +goose StatementBegin
CREATE FUNCTION jighub_tope_instalacion_fragmentos() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.visibility = 'publico'
       AND EXISTS (SELECT 1 FROM instance_settings WHERE key = 'tope_visibilidad' AND value IN ('private', 'internal')) THEN
        NEW.visibility := 'secreto';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: sin fila «tope_visibilidad» en instance_settings no cambia nada de lo que escribe la versión anterior
CREATE TRIGGER zz_jighub_tope_instalacion BEFORE INSERT OR UPDATE ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_tope_instalacion();
-- jighub:compatible: sin fila «tope_visibilidad» en instance_settings no cambia nada de lo que escribe la versión anterior
CREATE TRIGGER zz_jighub_tope_instalacion BEFORE INSERT OR UPDATE ON boards
    FOR EACH ROW EXECUTE FUNCTION jighub_tope_instalacion();
-- jighub:compatible: sin fila «tope_visibilidad» en instance_settings no cambia nada de lo que escribe la versión anterior
CREATE TRIGGER zz_jighub_tope_instalacion BEFORE INSERT OR UPDATE ON snippets
    FOR EACH ROW EXECUTE FUNCTION jighub_tope_instalacion_fragmentos();

-- +goose Down
DROP TRIGGER zz_jighub_tope_instalacion ON snippets;
DROP TRIGGER zz_jighub_tope_instalacion ON boards;
DROP TRIGGER zz_jighub_tope_instalacion ON projects;
DROP FUNCTION jighub_tope_instalacion_fragmentos();
DROP FUNCTION jighub_tope_instalacion();
