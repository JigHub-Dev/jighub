-- +goose NO TRANSACTION
-- La organización de una fila hija se copiaba de su fila padre solo al insertar. Con un UPDATE de la columna padre, una
-- organización podía dejar una fila suya colgando de algo de otra (la política solo mira org_id, que no cambiaba, y las
-- claves foráneas no miran las políticas). Ahora toda tabla de jighub_rls_aplicar lo vuelve a mirar también al cambiar.
-- Sin transacción única: cada tabla se bloquea solo lo que tarda en ponerle el disparador. Repetirla es inocuo.

-- +goose Up
-- El disparador que copia org_id de la fila padre, al insertar y al cambiar. jighub_mover_filas lee de la función el padre y
-- la columna («FROM padre WHERE id = NEW.columna»): no cambies esa forma. Si al cambiar la columna queda nula no se recalcula
-- (avisos y eventos sin proyecto): org_id lo sigue vigilando la política.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_copiar_org(tabla text, columna text, padre text, modo text) RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    fn text := 'jighub_org_de_' || tabla;
    msg text := format('jighub: %s.%s apunta a una fila de %s que no existe o no se ve desde esta organización (¿falta el contexto de organización?)', tabla, columna, padre);
BEGIN
    -- Al cambiar, un padre que no se ve falla en todos los modos: en los que admiten org_id nulo, la fila quedaría de nadie.
    EXECUTE format($f$
        CREATE OR REPLACE FUNCTION %1$I() RETURNS trigger LANGUAGE plpgsql AS $b$
        BEGIN
            SELECT org_id INTO NEW.org_id FROM %2$I WHERE id = NEW.%3$I;
            IF NEW.%3$I IS NOT NULL AND (NOT FOUND AND TG_OP = 'UPDATE' OR NEW.org_id IS NULL AND %4$L = 'estricta') THEN
                RAISE EXCEPTION %5$L USING ERRCODE = 'foreign_key_violation';
            END IF;
            RETURN NEW;
        END $b$$f$, fn, padre, columna, modo, msg);
    EXECUTE format('CREATE OR REPLACE TRIGGER a_org_id BEFORE INSERT ON %I FOR EACH ROW EXECUTE FUNCTION %I()', tabla, fn);
    EXECUTE format('CREATE OR REPLACE TRIGGER a_org_id_al_cambiar BEFORE UPDATE OF %2$I, org_id ON %1$I FOR EACH ROW WHEN (NEW.%2$I IS NOT NULL) EXECUTE FUNCTION %3$I()',
        tabla, columna, fn);
END $fn$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_aplicar(tabla text, columna text, padre text, modo text) RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    quien text := CASE modo WHEN 'compartida' THEN 'jighub_rls_ok_o_nulo' ELSE 'jighub_rls_ok' END;
BEGIN
    IF modo NOT IN ('estricta', 'anulable', 'compartida') THEN
        RAISE EXCEPTION 'jighub_rls_aplicar: modo % desconocido', modo;
    END IF;
    IF to_regclass(tabla) IS NULL THEN
        RAISE NOTICE 'jighub_rls_aplicar: la tabla % no existe, se salta', tabla;
        RETURN;
    END IF;
    EXECUTE format('ALTER TABLE %I ADD COLUMN IF NOT EXISTS org_id uuid', tabla);
    IF columna IS NOT NULL THEN
        EXECUTE format('UPDATE %I t SET org_id = p.org_id FROM %I p WHERE p.id = t.%I AND t.org_id IS NULL', tabla, padre, columna);
        PERFORM jighub_rls_copiar_org(tabla, columna, padre, modo);
    END IF;
    IF modo = 'estricta' THEN
        EXECUTE format('DELETE FROM %I WHERE org_id IS NULL', tabla); -- huérfanas sin clave foránea: basura
        EXECUTE format('ALTER TABLE %I ALTER COLUMN org_id SET NOT NULL', tabla);
    END IF;
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tabla);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tabla);
    EXECUTE format('DROP POLICY IF EXISTS aislada_por_org ON %I', tabla);
    EXECUTE format('CREATE POLICY aislada_por_org ON %I USING (%I(org_id)) WITH CHECK (%I(org_id))', tabla, quien, quien);
END $fn$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_quitar(tabla text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF to_regclass(tabla) IS NULL THEN RETURN; END IF;
    EXECUTE format('DROP POLICY IF EXISTS aislada_por_org ON %I', tabla);
    EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', tabla);
    EXECUTE format('ALTER TABLE %I DISABLE ROW LEVEL SECURITY', tabla);
    EXECUTE format('DROP TRIGGER IF EXISTS a_org_id_al_cambiar ON %I', tabla);
    EXECUTE format('DROP TRIGGER IF EXISTS a_org_id ON %I', tabla);
    EXECUTE format('DROP FUNCTION IF EXISTS %I()', 'jighub_org_de_' || tabla);
END $$;
-- +goose StatementEnd

-- Las filas cuya organización no es la de su fila padre, por tabla y sin su contenido. No cambia nada. Solo ve lo que ve
-- quien la llama: para la instalación entera, en mantenimiento. En las tablas 'anulable' un org_id nulo no cuenta.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_descuadres() RETURNS TABLE (tabla text, filas bigint) LANGUAGE plpgsql STABLE AS $$
DECLARE
    h record;
    n bigint;
BEGIN
    FOR h IN
        SELECT c.relname::text AS nombre, m.partes[1] AS padre, m.partes[2] AS columna,
               EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid AND pg_get_expr(p.polqual, c.oid) LIKE '%jighub_rls_ok_o_nulo%') AS compartida
        FROM pg_trigger t
        JOIN pg_class c ON c.oid = t.tgrelid
        JOIN pg_proc f ON f.oid = t.tgfoid
        CROSS JOIN LATERAL (SELECT regexp_match(f.prosrc, 'FROM\s+(\w+)\s+WHERE\s+id\s*=\s*NEW\.(\w+)') AS partes) m
        WHERE t.tgname = 'a_org_id' AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace
        ORDER BY c.relname
    LOOP
        EXECUTE format('SELECT count(*) FROM %I h JOIN %I p ON p.id = h.%I WHERE h.org_id IS DISTINCT FROM p.org_id AND (h.org_id IS NOT NULL OR %L::boolean)',
            h.nombre, h.padre, h.columna, h.compartida) INTO n;
        IF n > 0 THEN
            tabla := h.nombre;
            filas := n;
            RETURN NEXT;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- Las tablas que ya existían.
-- +goose StatementBegin
DO $$
DECLARE
    h record;
BEGIN
    FOR h IN
        SELECT c.relname::text AS tabla, m.partes[1] AS padre, m.partes[2] AS columna,
               coalesce(substring(f.prosrc FROM '''(\w+)''\s*=\s*''estricta'''), 'estricta') AS modo
        FROM pg_trigger t
        JOIN pg_class c ON c.oid = t.tgrelid
        JOIN pg_proc f ON f.oid = t.tgfoid
        CROSS JOIN LATERAL (SELECT regexp_match(f.prosrc, 'FROM\s+(\w+)\s+WHERE\s+id\s*=\s*NEW\.(\w+)') AS partes) m
        WHERE t.tgname = 'a_org_id' AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace
        ORDER BY c.relname
    LOOP
        PERFORM jighub_rls_copiar_org(h.tabla, h.columna, h.padre, h.modo);
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
-- Quedan las funciones nuevas (la de antes solo se distingue en no mirar al cambiar); se quitan los disparadores, salvo el de
-- las citas, que es de la migración anterior.
-- +goose StatementBegin
DO $$
DECLARE
    h record;
BEGIN
    FOR h IN
        SELECT c.relname::text AS tabla FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
        WHERE t.tgname = 'a_org_id_al_cambiar' AND NOT c.relispartition AND c.relname <> 'conv_refs'
          AND c.relnamespace = current_schema()::regnamespace
    LOOP
        EXECUTE format('DROP TRIGGER a_org_id_al_cambiar ON %I', h.tabla);
    END LOOP;
END $$;
-- +goose StatementEnd
