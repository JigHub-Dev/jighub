-- +goose Up
-- La auditoría vuelve a fallar en voz alta. Desde que sus políticas son solo de SELECT e INSERT (20261231000000), un
-- UPDATE o DELETE con la seguridad por filas puesta no encontraba filas y terminaba sin error: el trigger por fila no se
-- disparaba. Y el TRUNCATE de una partición suelta nunca tuvo trigger (los de sentencia no pasan a las particiones).
--
-- Un trigger por sentencia se dispara aunque no haya filas; va en la tabla padre y en cada partición. Las particiones
-- llevan además las mismas políticas que la padre: consultadas directamente no heredan las suyas y enseñaban la auditoría
-- de todas las organizaciones.

-- Protege una partición de audit_events. Toda partición nueva pasa por aquí (jighub_audit_ensure_partition).
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_proteger(particion regclass) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE format('CREATE OR REPLACE TRIGGER audit_events_solo_alta BEFORE UPDATE OR DELETE OR TRUNCATE ON %s '
                   'FOR EACH STATEMENT EXECUTE FUNCTION jighub_audit_inmutable()', particion);
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', particion);
    EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY', particion);
    EXECUTE format('DROP POLICY IF EXISTS lectura_por_org ON %s', particion);
    EXECUTE format('CREATE POLICY lectura_por_org ON %s FOR SELECT USING (jighub_rls_ok(org_id))', particion);
    EXECUTE format('DROP POLICY IF EXISTS alta_por_org ON %s', particion);
    EXECUTE format('CREATE POLICY alta_por_org ON %s FOR INSERT WITH CHECK (org_id IS NULL OR jighub_rls_ok(org_id))', particion);
END $$;
-- +goose StatementEnd

DROP TRIGGER audit_events_sin_truncate ON audit_events;
CREATE TRIGGER audit_events_solo_alta BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_audit_inmutable();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_audit_ensure_partition(m date) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    first_day date := date_trunc('month', m)::date;
    part text := 'audit_events_' || to_char(first_day, 'YYYY_MM');
BEGIN
    IF to_regclass(part) IS NULL THEN
        EXECUTE format('CREATE TABLE %I PARTITION OF audit_events FOR VALUES FROM (%L) TO (%L)',
                       part, first_day, (first_day + interval '1 month')::date);
        PERFORM jighub_audit_proteger(part::regclass);
    END IF;
END $$;
-- +goose StatementEnd

SELECT jighub_audit_proteger(inhrelid::regclass) FROM pg_inherits WHERE inhparent = 'audit_events'::regclass;

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE p regclass;
BEGIN
    FOR p IN SELECT inhrelid::regclass FROM pg_inherits WHERE inhparent = 'audit_events'::regclass
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS audit_events_solo_alta ON %s', p);
        EXECUTE format('DROP POLICY IF EXISTS lectura_por_org ON %s', p);
        EXECUTE format('DROP POLICY IF EXISTS alta_por_org ON %s', p);
        EXECUTE format('ALTER TABLE %s NO FORCE ROW LEVEL SECURITY', p);
        EXECUTE format('ALTER TABLE %s DISABLE ROW LEVEL SECURITY', p);
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_audit_ensure_partition(m date) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    first_day date := date_trunc('month', m)::date;
    part text := 'audit_events_' || to_char(first_day, 'YYYY_MM');
BEGIN
    IF to_regclass(part) IS NULL THEN
        EXECUTE format('CREATE TABLE %I PARTITION OF audit_events FOR VALUES FROM (%L) TO (%L)',
                       part, first_day, (first_day + interval '1 month')::date);
    END IF;
END $$;
-- +goose StatementEnd
DROP TRIGGER audit_events_solo_alta ON audit_events;
CREATE TRIGGER audit_events_sin_truncate BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_audit_inmutable();
DROP FUNCTION jighub_audit_proteger(regclass);
