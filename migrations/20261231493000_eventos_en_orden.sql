-- +goose Up
-- `GET …/projects/{o}/{p}/events` y la capa en vivo leen `events` con un cursor: «lo que venga después del id N». El id sale de
-- la secuencia al insertar, antes de confirmar, así que con dos escritores a la vez podía verse el 8 antes que el 7 y el cursor
-- lo saltaba para siempre. Con este cerrojo, dentro de un proyecto el id se toma con los anteriores ya confirmados (o
-- deshechos): el que llega segundo espera, y el orden de los ids es el orden en que se ven.
--
-- El id se vuelve a tomar DESPUÉS del cerrojo: el valor por defecto de la columna ya se había evaluado antes del disparador.
-- Los huecos que deja en la secuencia no importan.

-- +goose StatementBegin
CREATE FUNCTION jighub_eventos_en_orden() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('jighub:eventos:' || TG_TABLE_SCHEMA || ':' || NEW.project_id::text, 0));
    NEW.id := nextval(pg_get_serial_sequence(format('%I.%I', TG_TABLE_SCHEMA, TG_TABLE_NAME), 'id'));
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: no cambia columnas ni reglas; la versión anterior sigue insertando igual, solo en orden.
CREATE TRIGGER events_en_orden BEFORE INSERT ON events FOR EACH ROW WHEN (NEW.project_id IS NOT NULL)
    EXECUTE FUNCTION jighub_eventos_en_orden();

-- +goose Down
DROP TRIGGER events_en_orden ON events;
DROP FUNCTION jighub_eventos_en_orden();
