-- +goose Up
-- El nombre de un proyecto se guarda como lo escribió la persona; dos del mismo dueño que solo cambian en mayúsculas son el
-- mismo. Se comparan por su clave (en Go, nombres.Key). Solo A-Z, como los nombres que se admiten.
-- +goose StatementBegin
CREATE FUNCTION jighub_clave(nombre text) RETURNS text LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT translate(nombre, 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz')
$$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior solo escribe minúsculas, y entre ellas la clave es el propio nombre
CREATE UNIQUE INDEX projects_org_clave_key ON projects (org_id, jighub_clave(slug));
-- jighub:compatible: igual
CREATE UNIQUE INDEX project_reservations_clave_key ON project_reservations (org_id, jighub_clave(slug));
-- jighub:compatible: igual
CREATE UNIQUE INDEX project_imports_clave_active ON project_imports (org_id, jighub_clave(slug))
    WHERE state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering');
-- jighub:compatible: igual
CREATE UNIQUE INDEX migrations_clave_live_key ON migrations (org_id, jighub_clave(slug), source)
    WHERE state IN ('queued', 'running', 'waiting');
-- jighub:compatible: igual
CREATE UNIQUE INDEX project_redirects_clave_key ON project_redirects (org_id, jighub_clave(slug));

-- jighub:compatible: admite más que antes; nada de lo que escribe la versión anterior deja de valer
ALTER TABLE projects DROP CONSTRAINT projects_slug_format;
-- jighub:compatible: igual
ALTER TABLE projects ADD CONSTRAINT projects_slug_format CHECK (slug ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,60}$');

-- La dirección reservada de un traspaso o un cambio de nombre lo es escrita como sea.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_direccion_reservada() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    mismo uuid;
BEGIN
    IF TG_TABLE_NAME = 'projects' THEN
        mismo := NEW.id;
        -- Un alta que choca con una fila que ya está (ON CONFLICT) no crea nada.
        IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM projects WHERE org_id = NEW.org_id AND jigd_project = NEW.jigd_project) THEN
            RETURN NEW;
        END IF;
    END IF;
    IF EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = NEW.org_id AND jighub_clave(r.slug) = jighub_clave(NEW.slug)
               AND (mismo IS NULL OR r.project_id IS DISTINCT FROM mismo)) THEN
        RAISE EXCEPTION 'esa dirección es de un proyecto que se traspasó' USING ERRCODE = 'unique_violation',
            CONSTRAINT = 'jighub_direccion_reservada';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- Al reservar una dirección, la del mismo proyecto escrita de otra manera sobra (chocaría con la nueva).
-- +goose StatementBegin
CREATE FUNCTION jighub_redireccion_unica() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM project_redirects WHERE org_id = NEW.org_id AND jighub_clave(slug) = jighub_clave(NEW.slug) AND slug <> NEW.slug
        AND project_id IS NOT DISTINCT FROM NEW.project_id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin nombres con mayúsculas no borra nada
CREATE TRIGGER jighub_redireccion_unica BEFORE INSERT ON project_redirects
    FOR EACH ROW EXECUTE FUNCTION jighub_redireccion_unica();

-- +goose Down
DROP TRIGGER jighub_redireccion_unica ON project_redirects;
DROP FUNCTION jighub_redireccion_unica();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_direccion_reservada() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    mismo uuid;
BEGIN
    IF TG_TABLE_NAME = 'projects' THEN
        mismo := NEW.id;
        IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM projects WHERE org_id = NEW.org_id AND jigd_project = NEW.jigd_project) THEN
            RETURN NEW;
        END IF;
    END IF;
    IF EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = NEW.org_id AND r.slug = NEW.slug
               AND (mismo IS NULL OR r.project_id IS DISTINCT FROM mismo)) THEN
        RAISE EXCEPTION 'esa dirección es de un proyecto que se traspasó' USING ERRCODE = 'unique_violation',
            CONSTRAINT = 'jighub_direccion_reservada';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
ALTER TABLE projects DROP CONSTRAINT projects_slug_format;
ALTER TABLE projects ADD CONSTRAINT projects_slug_format CHECK (slug ~ '^[a-z0-9][a-z0-9._-]{0,60}$') NOT VALID;
DROP INDEX project_redirects_clave_key;
DROP INDEX migrations_clave_live_key;
DROP INDEX project_imports_clave_active;
DROP INDEX project_reservations_clave_key;
DROP INDEX projects_org_clave_key;
DROP FUNCTION jighub_clave(text);
