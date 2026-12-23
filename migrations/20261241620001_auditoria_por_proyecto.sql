-- +goose Up
-- La auditoría dice de qué proyecto es cada línea por su identificador, no por el nombre: un nombre queda libre al borrar un
-- proyecto y lo puede ocupar otro. El identificador lo pone la base al escribir (también lo que escribe la versión anterior).
ALTER TABLE audit_events ADD COLUMN project_id uuid;

-- El identificador que la línea lleva escrito.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_id(clase text, recurso text, detalle jsonb) RETURNS uuid LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN clase = 'project' AND recurso ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$' THEN recurso::uuid
        WHEN detalle ->> 'project_id' ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$' THEN (detalle ->> 'project_id')::uuid
    END
$$;
-- +goose StatementEnd

-- El nombre corto de proyecto que la línea escribe, de la organización de la línea (su nombre de ahora o uno de antes); nulo si
-- no nombra ninguno.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_nombre(org uuid, clase text, recurso text, detalle jsonb) RETURNS text LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT CASE
        WHEN x.dicho = '' THEN NULL
        WHEN strpos(x.dicho, '/') = 0 THEN x.dicho
        WHEN x.dicho ~ '^[^/]+/[^/]+$' AND (
            EXISTS (SELECT 1 FROM organizations o WHERE o.id = org AND lower(o.slug) = lower(split_part(x.dicho, '/', 1)))
            OR EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind = 'org' AND r.subject = org AND lower(r.slug) = lower(split_part(x.dicho, '/', 1))))
        THEN split_part(x.dicho, '/', 2)
    END
    FROM (SELECT CASE
        WHEN clase = 'project' THEN recurso
        ELSE coalesce(nullif(detalle ->> 'proyecto', ''), nullif(detalle ->> 'project', ''),
            CASE WHEN split_part(split_part(recurso, '#', 1), '@', 1) LIKE '%/%' THEN split_part(split_part(recurso, '#', 1), '@', 1) ELSE '' END)
    END AS dicho) x
$$;
-- +goose StatementEnd

-- Desde cuándo consta que el proyecto respondía en ese nombre de esa organización, mirando hasta `hasta`: su alta, la última vez
-- que dejó otro nombre, el último traspaso suyo y la última llegada anotada a ese nombre.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_desde(proyecto uuid, org uuid, nombre text, hasta timestamptz) RETURNS timestamptz LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT greatest(p.created_at,
        (SELECT max(n.created_at) FROM renamed_names n WHERE n.kind = 'project' AND n.subject = p.id AND n.created_at < hasta
            AND jighub_clave(n.slug) <> jighub_clave(nombre)),
        (SELECT max(r.created_at) FROM project_redirects r WHERE r.project_id = p.id AND r.created_at < hasta),
        (SELECT max(t.at) FROM audit_events t WHERE t.action = 'project.transferred' AND t.org_id = org AND t.resource_kind = 'project'
            AND t.result = 'ok' AND jighub_clave(t.resource_id) = jighub_clave(nombre) AND t.at < hasta))
    FROM projects p WHERE p.id = proyecto
$$;
-- +goose StatementEnd

-- De qué proyecto es una línea. Con identificador, ese (aunque se haya renombrado, traspasado o borrado). Las líneas sin él solo
-- se atribuyen por el nombre si son de cuando ese proyecto ya respondía en él; si no se puede saber, de ninguno. Quien la llama
-- va en mantenimiento: mira direcciones de antes de cualquier organización.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_proyecto_de(org uuid, cuando timestamptz, guardado uuid, clase text, recurso text, detalle jsonb)
RETURNS uuid LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT coalesce(guardado, jighub_audit_id(clase, recurso, detalle), (
        SELECT c.id FROM (SELECT jighub_audit_nombre(org, clase, recurso, detalle) AS nombre) n
        CROSS JOIN LATERAL (
            SELECT p.id FROM projects p
            WHERE p.org_id = org AND jighub_clave(p.slug) = jighub_clave(n.nombre)
              AND cuando >= jighub_audit_desde(p.id, org, n.nombre, 'infinity')
            UNION ALL
            SELECT r.project_id FROM project_redirects r
            WHERE r.org_id = org AND jighub_clave(r.slug) = jighub_clave(n.nombre) AND r.project_id IS NOT NULL
              AND cuando <= r.created_at AND cuando >= jighub_audit_desde(r.project_id, org, n.nombre, r.created_at)
        ) c
        WHERE org IS NOT NULL AND n.nombre IS NOT NULL
        LIMIT 1))
$$;
-- +goose StatementEnd

-- Al escribir, el nombre es el de ahora (o el que se acaba de dejar en la misma operación). Una línea con fecha vieja no se
-- resuelve aquí: con los nombres de hoy podría caer en otro proyecto. Lee los proyectos en mantenimiento, sea cual sea el
-- contexto de quien escribe.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_poner_proyecto() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    antes text;
    nombre text;
BEGIN
    IF NEW.project_id IS NOT NULL OR NEW.at < now() - interval '1 hour' THEN
        RETURN NEW;
    END IF;
    NEW.project_id := jighub_audit_id(NEW.resource_kind, NEW.resource_id, NEW.detail);
    IF NEW.project_id IS NOT NULL OR NEW.org_id IS NULL THEN
        RETURN NEW;
    END IF;
    antes := coalesce(current_setting('jighub.bypass', true), '');
    PERFORM set_config('jighub.bypass', 'on', true);
    nombre := jighub_audit_nombre(NEW.org_id, NEW.resource_kind, NEW.resource_id, NEW.detail);
    IF nombre IS NOT NULL THEN
        SELECT p.id INTO NEW.project_id FROM projects p WHERE p.org_id = NEW.org_id AND jighub_clave(p.slug) = jighub_clave(nombre);
        IF NEW.project_id IS NULL THEN
            SELECT r.project_id INTO NEW.project_id FROM project_redirects r
            WHERE r.org_id = NEW.org_id AND jighub_clave(r.slug) = jighub_clave(nombre) LIMIT 1;
        END IF;
    END IF;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo rellena la columna nueva; la versión anterior sigue escribiendo igual y no la lee.
CREATE TRIGGER audit_events_proyecto BEFORE INSERT ON audit_events
    FOR EACH ROW EXECUTE FUNCTION jighub_audit_poner_proyecto();

-- +goose Down
DROP TRIGGER audit_events_proyecto ON audit_events;
DROP FUNCTION jighub_audit_poner_proyecto();
DROP FUNCTION jighub_audit_proyecto_de(uuid, timestamptz, uuid, text, text, jsonb);
DROP FUNCTION jighub_audit_desde(uuid, uuid, text, timestamptz);
DROP FUNCTION jighub_audit_nombre(uuid, text, text, jsonb);
DROP FUNCTION jighub_audit_id(text, text, jsonb);
ALTER TABLE audit_events DROP COLUMN project_id;
