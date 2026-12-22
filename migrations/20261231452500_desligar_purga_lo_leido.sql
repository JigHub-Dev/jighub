-- Lo que jighub guarda leído de jig no puede pasar de un proyecto de jig a otro. Se hace en la base para que valga también con
-- la versión anterior en marcha (al desligar no borraba path_touch, blame_cache ni project_figures) y con un trabajo que empezó
-- antes de desligar y escribe después (lee jig por el nombre, que ya puede ser de otra organización).
--
-- 1. Al desligar, volver a enlazar o salir de la duda se borran las cachés de la fila: todas se rehacen desde jig. No se toca
--    nada escrito por una persona, ni los `fixes` pendientes: el índice no vuelve a mirar esos @N y se perderían.
-- 2. En una fila desligada no se guarda nada leído de jig: la escritura se descarta sin error.
-- 3. Se borra lo que dejaron las filas desligadas antes de ahora (path_touch, blame_cache y project_figures).
--
-- Las tablas que se crean después de esta migración (path_current, project_figures) no llevan la guarda: la primera la escribe el
-- disparador de path_touch y la segunda se calcula en la base desde tablas que sí la llevan.

-- +goose Up

-- Corre con el rol y el contexto de quien actualiza la fila: la seguridad por filas vale igual aquí.
-- +goose StatementBegin
CREATE FUNCTION jighub_enlace_decidido() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM trunk_index WHERE project_id = NEW.id;
    DELETE FROM trunk_index_state WHERE project_id = NEW.id;
    DELETE FROM path_touch WHERE project_id = NEW.id;
    DELETE FROM path_current WHERE project_id = NEW.id;
    DELETE FROM blame_cache WHERE project_id = NEW.id;
    DELETE FROM symbol_file WHERE project_id = NEW.id;
    DELETE FROM symbol_def WHERE project_id = NEW.id;
    DELETE FROM code_file WHERE project_id = NEW.id;
    DELETE FROM code_index_state WHERE project_id = NEW.id;
    DELETE FROM project_gallery WHERE project_id = NEW.id;
    DELETE FROM project_facets WHERE project_id = NEW.id;
    DELETE FROM project_figures WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga y enlaza igual; solo se borran además cachés que se rehacen solas.
CREATE TRIGGER jighub_enlace_decidido AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name OR (OLD.jigd_doubt_ms IS NOT NULL AND NEW.jigd_doubt_ms IS NULL))
    EXECUTE FUNCTION jighub_enlace_decidido();

-- FOR KEY SHARE: desligar cambia jigd_project, que está en un índice único, y por eso toma la fila FOR UPDATE. Quien escribe
-- mientras tanto espera a que termine y ve la fila ya desligada; no estorba a otros cambios del proyecto.
-- +goose StatementBegin
CREATE FUNCTION jighub_solo_enlazada() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text;
BEGIN
    SELECT jigd_unlinked_name INTO antes FROM projects WHERE id = NEW.project_id FOR KEY SHARE;
    IF antes IS NOT NULL THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior inserta igual; en una fila desligada no queda nada.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON trunk_index FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON trunk_index_state FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON path_touch FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON blame_cache FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON symbol_file FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON symbol_def FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON code_file FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON code_index_state FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON project_gallery FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON project_facets FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON change_authorship FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON verify_runs FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- De los eventos, solo las clases que salen de jig (`jigEvents` en internal/accounts/identidad.go): los de issues, discusiones
-- y demás se siguen guardando. Sin evento no hay avisos, correo ni webhook.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind IN ('land', 'incidente', 'incidente-cerrado', 'reversion', 'reparacion', 'reparo', 'parado', 'atascado', 'aprobacion',
        'decision', 'resumen-tarea', 'verify.green', 'verify.red'))
    EXECUTE FUNCTION jighub_solo_enlazada();

-- Las filas ya desligadas. Va detrás de los disparadores, que hasta el final de la migración no dejan escribir a nadie más.
SELECT set_config('jighub.bypass', 'on', true);
DELETE FROM path_touch WHERE project_id IN (SELECT id FROM projects WHERE jigd_unlinked_name IS NOT NULL);
DELETE FROM blame_cache WHERE project_id IN (SELECT id FROM projects WHERE jigd_unlinked_name IS NOT NULL);
-- project_figures se crea después (20261231515000): en una base nueva todavía no está.
-- +goose StatementBegin
DO $$ BEGIN
    IF to_regclass('project_figures') IS NOT NULL THEN
        DELETE FROM project_figures WHERE project_id IN (SELECT id FROM projects WHERE jigd_unlinked_name IS NOT NULL);
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER b_solo_enlazada ON events;
DROP TRIGGER b_solo_enlazada ON verify_runs;
DROP TRIGGER b_solo_enlazada ON change_authorship;
DROP TRIGGER b_solo_enlazada ON project_facets;
DROP TRIGGER b_solo_enlazada ON project_gallery;
DROP TRIGGER b_solo_enlazada ON code_index_state;
DROP TRIGGER b_solo_enlazada ON code_file;
DROP TRIGGER b_solo_enlazada ON symbol_def;
DROP TRIGGER b_solo_enlazada ON symbol_file;
DROP TRIGGER b_solo_enlazada ON blame_cache;
DROP TRIGGER b_solo_enlazada ON path_touch;
DROP TRIGGER b_solo_enlazada ON trunk_index_state;
DROP TRIGGER b_solo_enlazada ON trunk_index;
DROP FUNCTION jighub_solo_enlazada();
DROP TRIGGER jighub_enlace_decidido ON projects;
DROP FUNCTION jighub_enlace_decidido();
