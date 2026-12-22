-- +goose Up
-- La regla de las copias (derivados), en un solo sitio (docs/DECISIONES.md «Copias y visibilidad»): una copia nunca es más visible
-- que su original, y lo que no es público no se copia fuera de su organización. Vive en la base para que la cumpla cualquier camino
-- que escriba `projects`. Las funciones tocan filas de otras organizaciones: ponen `jighub.bypass` solo para su consulta y lo dejan
-- como estaba. `visibility_cap` es el tope de una copia; nulo, no lo es.
ALTER TABLE projects ADD COLUMN visibility_cap text CHECK (visibility_cap IN ('private', 'internal', 'public'));

-- +goose StatementBegin
CREATE FUNCTION jighub_rango(v text) RETURNS int LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE v WHEN 'public' THEN 2 WHEN 'internal' THEN 1 ELSE 0 END
$$;
-- +goose StatementEnd

-- Lo que ya había: cada copia baja hasta su original (y las copias de las copias) y queda con su tope. Las de un original ya
-- borrado se quedan como están, sin poder subir. jig se corrige solo en la vuelta siguiente (syncVisibility).
SELECT set_config('jighub.bypass', 'on', true);
-- +goose StatementBegin
DO $$
BEGIN
    LOOP
        UPDATE projects c SET visibility = o.visibility FROM projects o
         WHERE c.origin_project_id = o.id AND jighub_rango(c.visibility) > jighub_rango(o.visibility);
        EXIT WHEN NOT FOUND;
    END LOOP;
END $$;
-- +goose StatementEnd
UPDATE projects c SET visibility_cap = o.visibility FROM projects o WHERE c.origin_project_id = o.id;
UPDATE projects SET visibility_cap = visibility WHERE fork_state IS NOT NULL AND origin_project_id IS NULL;
SELECT set_config('jighub.bypass', 'off', true);

-- Al nacer la copia y al cambiar su visibilidad o su organización.
-- +goose StatementBegin
CREATE FUNCTION jighub_copia_tope() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
    o_org uuid;
    o_vis text;
    nace boolean := false; -- empieza a ser copia en esta escritura
BEGIN
    IF NEW.origin_project_id IS NOT NULL THEN
        IF TG_OP = 'INSERT' THEN
            nace := true;
        ELSE
            nace := OLD.origin_project_id IS NULL;
        END IF;
    END IF;
    IF nace THEN
        PERFORM set_config('jighub.bypass', 'on', true);
        -- FOR SHARE: si el original está cambiando de visibilidad, uno espera al otro y la copia no se le escapa.
        SELECT org_id, visibility INTO o_org, o_vis FROM projects WHERE id = NEW.origin_project_id FOR SHARE;
        PERFORM set_config('jighub.bypass', antes, true);
        IF o_vis IS DISTINCT FROM 'public' AND o_org IS DISTINCT FROM NEW.org_id THEN
            RAISE EXCEPTION 'un proyecto que no es público no se copia fuera de su organización'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_copia_fuera';
        END IF;
        -- Si ya tenía tope (su original se borró y se registra otro), vale el más bajo.
        IF NEW.visibility_cap IS NULL OR jighub_rango(o_vis) < jighub_rango(NEW.visibility_cap) THEN
            NEW.visibility_cap := o_vis;
        END IF;
        IF jighub_rango(NEW.visibility) > jighub_rango(NEW.visibility_cap) THEN
            NEW.visibility := NEW.visibility_cap;
        END IF;
        RETURN NEW;
    END IF;
    -- Al borrarse el original la clave foránea pone el origen a nulo; el tope se queda como estaba.
    IF TG_OP = 'UPDATE' THEN
        IF NEW.org_id IS DISTINCT FROM OLD.org_id AND NEW.visibility_cap <> 'public' THEN
            RAISE EXCEPTION 'una copia de algo que no es público no cambia de organización'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_copia_fuera';
        END IF;
    END IF;
    IF jighub_rango(NEW.visibility) > jighub_rango(NEW.visibility_cap) AND NEW.visibility_cap IS NOT NULL THEN
        RAISE EXCEPTION 'una copia no puede ser más visible que su original'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_tope_de_copia';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: la versión anterior ya no permitía publicar una copia por encima de su original; ahora lo impide la base
CREATE TRIGGER jighub_copia_tope BEFORE INSERT OR UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION jighub_copia_tope();

-- Al cambiar el original, sus copias bajan con él (y, en cadena, las copias de las copias). Subir el original solo sube el tope.
-- +goose StatementBegin
CREATE FUNCTION jighub_copias_siguen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE projects SET visibility_cap = NEW.visibility,
           visibility = CASE WHEN jighub_rango(visibility) > jighub_rango(NEW.visibility) THEN NEW.visibility ELSE visibility END
     WHERE origin_project_id = NEW.id;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jighub_copias_siguen AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.visibility IS DISTINCT FROM NEW.visibility) EXECUTE FUNCTION jighub_copias_siguen();

-- Borrar una copia intermedia no suelta a las suyas: pasan a colgar del original de la borrada. El nombre del disparador va antes
-- que los de las claves foráneas (RI_…), que si no ya habrían puesto el origen a nulo.
-- +goose StatementBegin
CREATE FUNCTION jighub_copias_heredan() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE projects SET origin_project_id = OLD.origin_project_id, origin_tx = least(origin_tx, OLD.origin_tx)
     WHERE origin_project_id = OLD.id AND id <> OLD.origin_project_id
       AND EXISTS (SELECT 1 FROM projects g WHERE g.id = OLD.origin_project_id);
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER "AA_jighub_copias_heredan" AFTER DELETE ON projects FOR EACH ROW
    WHEN (OLD.origin_project_id IS NOT NULL) EXECUTE FUNCTION jighub_copias_heredan();

-- +goose Down
DROP TRIGGER "AA_jighub_copias_heredan" ON projects;
DROP TRIGGER jighub_copias_siguen ON projects;
DROP TRIGGER jighub_copia_tope ON projects;
DROP FUNCTION jighub_copias_heredan();
DROP FUNCTION jighub_copias_siguen();
DROP FUNCTION jighub_copia_tope();
ALTER TABLE projects DROP COLUMN visibility_cap;
DROP FUNCTION jighub_rango(text);
