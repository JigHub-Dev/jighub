-- +goose Up
-- El cierre pendiente en jig lo apunta la base, en la misma transacción que cambia `projects`, venga de donde venga el cambio
-- (alta, ajustes, copias y sus disparadores, borrado): ningún camino puede olvidarlo. `confirm_only`: jighub no sabe que jig
-- esté abierto (un alta que no es pública, un jig que no contestó); se comprueba, pero no sale de los tokens. `version` cambia
-- con cada apunte: quien confirma un cierre borra solo lo que había cuando leyó. No escribe sobre los proyectos que ya existen.
ALTER TABLE jig_pending_closes ADD COLUMN confirm_only boolean NOT NULL DEFAULT false;
-- jighub:compatible: la versión anterior no escribe la columna y el valor por omisión la rellena; la tabla tiene pocas filas
ALTER TABLE jig_pending_closes ADD COLUMN version bigserial NOT NULL;

-- Con los permisos del dueño y el esquema de la migración: apunta con cualquier rol y en cualquier contexto de organización.
-- +goose StatementBegin
CREATE FUNCTION jighub_apunta_cierre() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    nombre text;
    solo boolean := false;
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.visibility <> 'public' THEN
            RETURN NULL;
        END IF;
        nombre := OLD.jigd_project;
    ELSIF TG_OP = 'INSERT' THEN
        IF NEW.visibility = 'public' THEN
            RETURN NULL;
        END IF;
        nombre := NEW.jigd_project;
        solo := true;
    ELSE
        IF NEW.jigd_project IS DISTINCT FROM OLD.jigd_project AND OLD.visibility = 'public' THEN
            INSERT INTO jig_pending_closes (jigd_project) VALUES (OLD.jigd_project)
            ON CONFLICT (jigd_project) DO UPDATE SET confirm_only = false, version = EXCLUDED.version;
        END IF;
        IF jighub_rango(NEW.visibility) >= jighub_rango(OLD.visibility) THEN
            RETURN NULL;
        END IF;
        nombre := NEW.jigd_project;
        solo := OLD.visibility <> 'public';
    END IF;
    INSERT INTO jig_pending_closes (jigd_project, confirm_only) VALUES (nombre, solo)
    ON CONFLICT (jigd_project) DO UPDATE
        SET confirm_only = jig_pending_closes.confirm_only AND EXCLUDED.confirm_only, version = EXCLUDED.version;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- Sin lista de columnas: `jighub_copia_tope` cambia la visibilidad desde BEFORE y `UPDATE OF visibility` no saltaría.
-- jighub:compatible: no rechaza ni cambia ninguna escritura; solo apunta en una tabla que la versión anterior lee o no usa
CREATE TRIGGER jighub_apunta_cierre AFTER INSERT OR UPDATE OR DELETE ON projects FOR EACH ROW EXECUTE FUNCTION jighub_apunta_cierre();

-- +goose Down
DROP TRIGGER jighub_apunta_cierre ON projects;
DROP FUNCTION jighub_apunta_cierre();
ALTER TABLE jig_pending_closes DROP COLUMN version;
ALTER TABLE jig_pending_closes DROP COLUMN confirm_only;
