-- +goose NO TRANSACTION
-- Las tablas que traen su propia organización y además apuntan a un proyecto no comprobaban que el proyecto fuera de esa
-- organización: con SQL a mano se podía colgar una etiqueta, un webhook o un envío propios del proyecto de otra. Ahora se mira al
-- insertar y al cambiar. Cada sentencia va sola: cada tabla se bloquea solo lo que tarda en ponerle el disparador.

-- +goose Up
-- Vale para una columna uuid o uuid[]. El proyecto que no se ve desde el contexto cuenta como ajeno.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_proyecto_de_la_org() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    valor jsonb := to_jsonb(NEW) -> TG_ARGV[0];
BEGIN
    IF EXISTS (
        SELECT 1 FROM jsonb_array_elements_text(CASE jsonb_typeof(valor) WHEN 'array' THEN valor ELSE jsonb_build_array(valor) END) AS x(id)
        WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = x.id::uuid AND p.org_id = NEW.org_id)
    ) THEN
        RAISE EXCEPTION 'jighub: %.% apunta a un proyecto que no es de la organización de la fila', TG_TABLE_NAME, TG_ARGV[0]
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- La llaman las migraciones de toda tabla con org_id propio (o copiado de otro padre) y una columna de proyecto que deba ser de
-- esa organización. `vivas` dice qué filas cuentan como descuadre (alias h la fila y p el proyecto): las ya cerradas que un
-- traspaso deja en la organización de antes son historia.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_proyecto_propio(tabla text, columna text, vivas text DEFAULT 'true') RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
    EXECUTE format('CREATE OR REPLACE TRIGGER a_org_proyecto BEFORE INSERT OR UPDATE OF %2$I, org_id ON %1$I FOR EACH ROW '
        'WHEN (NEW.%2$I IS NOT NULL AND NEW.org_id IS NOT NULL) EXECUTE FUNCTION jighub_proyecto_de_la_org(%2$L)', tabla, columna);
    EXECUTE format('COMMENT ON TRIGGER a_org_proyecto ON %I IS %L', tabla, vivas);
END $fn$;
-- +goose StatementEnd

-- Las filas que apuntan a un proyecto de otra organización, por tabla y columna y sin su contenido. No cambia nada. Como
-- jighub_rls_descuadres, para la instalación entera va en mantenimiento.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_proyecto_descuadres() RETURNS TABLE (tabla text, filas bigint) LANGUAGE plpgsql STABLE AS $$
DECLARE
    h record;
    n bigint;
BEGIN
    FOR h IN
        SELECT c.relname::text AS nombre, a.attname::text AS columna, a.atttypid = 'uuid[]'::regtype AS lista,
               coalesce(obj_description(t.oid, 'pg_trigger'), 'true') AS vivas
        FROM pg_trigger t
        JOIN pg_class c ON c.oid = t.tgrelid
        JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = split_part(encode(t.tgargs, 'escape'), '\000', 1)
        WHERE t.tgname = 'a_org_proyecto' AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace
        ORDER BY c.relname
    LOOP
        EXECUTE format('SELECT count(*) FROM %I h WHERE h.org_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects p '
            'WHERE p.id = %s AND p.org_id IS DISTINCT FROM h.org_id AND (%s))',
            h.nombre, format(CASE WHEN h.lista THEN 'ANY (h.%I)' ELSE 'h.%I' END, h.columna), h.vivas) INTO n;
        IF n > 0 THEN
            tabla := h.nombre || '.' || h.columna;
            filas := n;
            RETURN NEXT;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la aplicación anterior ya toma organización y proyecto del mismo proyecto; solo se rechaza lo cruzado.
SELECT jighub_proyecto_propio('labels', 'project_id');
SELECT jighub_proyecto_propio('migrations', 'project_id');
SELECT jighub_proyecto_propio('org_discussions', 'project_id');
SELECT jighub_proyecto_propio('org_invitations', 'project_id', 'h.revoked_at IS NULL AND h.used_at IS NULL');
SELECT jighub_proyecto_propio('org_member_invites', 'project_id', 'h.outcome IS NULL');
SELECT jighub_proyecto_propio('project_deploy_keys', 'project_id');
SELECT jighub_proyecto_propio('project_imports', 'project_id');
SELECT jighub_proyecto_propio('project_mirrors', 'project_id');
SELECT jighub_proyecto_propio('project_push_mirrors', 'project_id');
SELECT jighub_proyecto_propio('project_transfer_requests', 'project_id', 'h.outcome IS NULL');
SELECT jighub_proyecto_propio('storage_holds', 'project_id', 'h.expires_at > now()');
SELECT jighub_proyecto_propio('webhooks', 'project_id');
-- La lista de proyectos de una instalación conserva el que se traspasó después: no da acceso, y no es un descuadre.
SELECT jighub_proyecto_propio('app_installations', 'project_ids',
    'NOT EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = h.org_id AND r.project_id = p.id)');
-- Su organización es la de su tablero o su propuesta; el proyecto tiene que ser de la misma.
SELECT jighub_proyecto_propio('board_items', 'project_id');
SELECT jighub_proyecto_propio('proposal_auto_merges', 'project_id');

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE
    h record;
BEGIN
    FOR h IN
        SELECT c.relname::text AS tabla FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
        WHERE t.tgname = 'a_org_proyecto' AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace
    LOOP
        EXECUTE format('DROP TRIGGER a_org_proyecto ON %I', h.tabla);
    END LOOP;
END $$;
-- +goose StatementEnd
DROP FUNCTION IF EXISTS jighub_proyecto_descuadres();
DROP FUNCTION IF EXISTS jighub_proyecto_propio(text, text, text);
DROP FUNCTION IF EXISTS jighub_proyecto_de_la_org();
