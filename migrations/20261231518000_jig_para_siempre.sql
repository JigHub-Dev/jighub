-- Un proyecto de jighub pertenece para siempre a un solo proyecto de jig: lo que guarda (autoría, pruebas, revisiones, issues,
-- @N, incidentes, espejos) es de ese. Se hace en la base para que valga por cualquier vía, también con la versión anterior en
-- marcha, que al desligar borraba la huella y al volver a enlazar anotaba la del proyecto que hubiera.
--
-- 1. La huella anotada (identificador y fecha de creación en jig) no se borra ni se cambia. Se puede anotar la que falta.
-- 2. Al desligar o quedar en duda se pausa el espejo. Lo reanuda una persona: volver a enlazar no lo hace.

-- +goose Up

-- +goose StatementBegin
CREATE FUNCTION jighub_jig_para_siempre() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.jigd_project_id := COALESCE(OLD.jigd_project_id, NEW.jigd_project_id);
    NEW.jigd_created_ms := COALESCE(OLD.jigd_created_ms, NEW.jigd_created_ms);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga y enlaza sin error; la huella se conserva.
CREATE TRIGGER jighub_jig_para_siempre BEFORE UPDATE OF jigd_project_id, jigd_created_ms ON projects FOR EACH ROW
    EXECUTE FUNCTION jighub_jig_para_siempre();

-- Corre con el rol y el contexto de quien actualiza la fila: la seguridad por filas vale igual aquí.
-- +goose StatementBegin
CREATE FUNCTION jighub_pausa_espejo_sin_jig() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE project_mirrors SET status = 'pausado', pause_reason = 'enlace', running_since = NULL, updated_at = now(),
        error = 'El proyecto dejó de estar enlazado con su proyecto de jig. No se reanuda solo.'
    WHERE project_id = NEW.id AND status <> 'pausado';
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior ya sabe mostrar y reanudar un espejo pausado.
CREATE TRIGGER jighub_pausa_espejo_sin_jig AFTER UPDATE ON projects FOR EACH ROW
    WHEN ((OLD.jigd_unlinked_name IS NULL AND NEW.jigd_unlinked_name IS NOT NULL)
        OR (OLD.jigd_doubt_ms IS NULL AND NEW.jigd_doubt_ms IS NOT NULL))
    EXECUTE FUNCTION jighub_pausa_espejo_sin_jig();

-- +goose Down
DROP TRIGGER jighub_pausa_espejo_sin_jig ON projects;
DROP FUNCTION jighub_pausa_espejo_sin_jig();
DROP TRIGGER jighub_jig_para_siempre ON projects;
DROP FUNCTION jighub_jig_para_siempre();
