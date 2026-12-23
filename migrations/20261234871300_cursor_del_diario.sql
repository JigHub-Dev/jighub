-- Hasta dónde leyó internal/live el diario de jig para apuntar lo que jig no conserva siempre (choques y por qué un @N entró sin
-- `check`): sin esto, tras un arranque lo que pasó con jighub parado se quedaba sin apuntar en los proyectos sin choques
-- previos. seq es el cursor del diario. Una fila por proyecto.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE land_diary_cursor (
    project_id uuid   PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    seq        bigint NOT NULL
);
SELECT jighub_rls_aplicar('land_diary_cursor', 'project_id', 'projects', 'estricta');

-- El cursor de un proyecto de jig no vale para otro (igual que land_clashes).
-- jighub:compatible: el disparador es de la tabla nueva.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON land_diary_cursor FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_cursor_fuera() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM land_diary_cursor WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga y enlaza igual; solo se borra además una tabla que no conoce.
CREATE TRIGGER jighub_cursor_fuera AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name OR (OLD.jigd_doubt_ms IS NOT NULL AND NEW.jigd_doubt_ms IS NULL))
    EXECUTE FUNCTION jighub_cursor_fuera();

-- +goose Down
DROP TRIGGER jighub_cursor_fuera ON projects;
DROP FUNCTION jighub_cursor_fuera();
SELECT jighub_rls_quitar('land_diary_cursor');
DROP TABLE land_diary_cursor;
