-- +goose Up
-- Al borrar una copia intermedia, las suyas pasan a colgar del original pero pueden llevar lo privado de la borrada: el tope que
-- tenían por ella se guarda aparte (`visibility_cap_inherited`) y manda siempre el más bajo, cambie lo que cambie el original.
ALTER TABLE projects ADD COLUMN visibility_cap_inherited text CHECK (visibility_cap_inherited IN ('private', 'internal', 'public'));

-- La menos visible de las dos; un nulo no limita.
-- +goose StatementBegin
CREATE FUNCTION jighub_menor(a text, b text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN a IS NULL THEN b WHEN b IS NULL OR jighub_rango(a) <= jighub_rango(b) THEN a ELSE b END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copia_tope() RETURNS trigger LANGUAGE plpgsql AS $$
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
        -- El tope que ya tuviera (su original se borró y se registra otro) no se pierde nunca.
        NEW.visibility_cap_inherited := jighub_menor(NEW.visibility_cap_inherited, NEW.visibility_cap);
        NEW.visibility_cap := jighub_menor(o_vis, NEW.visibility_cap_inherited);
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
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copias_siguen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE projects SET visibility_cap = jighub_menor(NEW.visibility, visibility_cap_inherited),
           visibility = jighub_menor(visibility, jighub_menor(NEW.visibility, visibility_cap_inherited))
     WHERE origin_project_id = NEW.id;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copias_heredan() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE projects SET origin_project_id = OLD.origin_project_id, origin_tx = least(origin_tx, OLD.origin_tx),
           visibility_cap_inherited = jighub_menor(visibility_cap_inherited, visibility_cap)
     WHERE origin_project_id = OLD.id AND id <> OLD.origin_project_id
       AND EXISTS (SELECT 1 FROM projects g WHERE g.id = OLD.origin_project_id);
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copia_tope() RETURNS trigger LANGUAGE plpgsql AS $$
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
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copias_siguen() RETURNS trigger LANGUAGE plpgsql AS $$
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
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_copias_heredan() RETURNS trigger LANGUAGE plpgsql AS $$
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
DROP FUNCTION jighub_menor(text, text);
ALTER TABLE projects DROP COLUMN visibility_cap_inherited;
