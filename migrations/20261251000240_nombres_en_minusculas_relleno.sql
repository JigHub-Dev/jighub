-- +goose NO TRANSACTION
-- Rellena las columnas de 000230 por tandas, cada una en su transacción. La tanda no espera a nadie: la fila que otra
-- transacción tenga tomada se salta (SKIP LOCKED) y se vuelve a por ella al final, sin ninguna fila retenida mientras tanto,
-- hasta que no quede ninguna. Así ninguna escritura espera más que lo que dura una tanda. El plazo de bloqueo corto es para lo
-- que no se puede saltar (la tabla tomada): la tanda se deshace y se repite. Cortado a medias, se repite y sigue por lo que
-- falte. Después, los índices, sin parar las escrituras: CONCURRENTLY espera sin plazo a las transacciones abiertas. El DROP
-- quita el resto inválido de un intento cortado.
-- Si pasa un minuto sin poder rellenar ninguna fila, se rinde con un error en vez de insistir sin fin: lo ya rellenado queda
-- guardado y al volver a migrar sigue por lo que falte.

-- +goose Up
SET lock_timeout = '500ms';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.jighub_relleno_parado(tabla text, ultimo timestamptz) RETURNS void LANGUAGE plpgsql AS $f$
BEGIN
    IF clock_timestamp() - ultimo > interval '60 seconds' THEN
        RAISE EXCEPTION 'relleno de %: 60 s sin poder rellenar ninguna fila porque otra transacción las tiene tomadas. Lo ya rellenado queda guardado: cierra esa transacción (búscala con SELECT pid, usename, state, now() - xact_start, left(query, 100) FROM pg_stat_activity WHERE xact_start IS NOT NULL ORDER BY xact_start) y vuelve a migrar, que sigue donde quedó', tabla;
    END IF;
END $f$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    desde uuid := '00000000-0000-0000-0000-000000000000';
    hasta uuid;
    faltan uuid[] := '{}';
    pendientes uuid[];
    hechas bigint;
    ultimo timestamptz := clock_timestamp(); -- la última vez que avanzó
BEGIN
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true); -- dura lo que la tanda
        SELECT t.k INTO hasta FROM (SELECT id AS k FROM issues WHERE id > desde ORDER BY id LIMIT 2000) t
            ORDER BY t.k DESC LIMIT 1;
        EXIT WHEN hasta IS NULL;
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT id FROM issues
                WHERE id > desde AND id <= hasta AND author_key IS NULL FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE issues i SET author_key = lower(i.author_name) FROM libres l WHERE i.id = l.id;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN -- la tanda entera queda pendiente
            hechas := 0;
        END;
        pendientes := ARRAY(SELECT DISTINCT id FROM issues WHERE id > desde AND id <= hasta AND author_key IS NULL);
        faltan := faltan || pendientes;
        desde := hasta;
        COMMIT;
        IF hechas > 0 OR cardinality(pendientes) = 0 THEN
            ultimo := clock_timestamp();
        END IF;
        PERFORM pg_temp.jighub_relleno_parado('issues', ultimo);
    END LOOP;
    -- Las que estaban tomadas.
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true);
        EXIT WHEN NOT EXISTS (SELECT 1 FROM issues WHERE id = ANY (faltan) AND author_key IS NULL);
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT id FROM issues
                WHERE id = ANY (faltan) AND author_key IS NULL LIMIT 2000 FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE issues i SET author_key = lower(i.author_name) FROM libres l WHERE i.id = l.id;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            hechas := 0;
        END;
        COMMIT;
        IF hechas > 0 THEN
            ultimo := clock_timestamp();
        ELSE
            PERFORM pg_temp.jighub_relleno_parado('issues', ultimo);
            PERFORM pg_sleep(0.5);
            COMMIT;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    desde uuid := '00000000-0000-0000-0000-000000000000';
    hasta uuid;
    faltan uuid[] := '{}';
    pendientes uuid[];
    hechas bigint;
    ultimo timestamptz := clock_timestamp(); -- la última vez que avanzó
BEGIN
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true); -- dura lo que la tanda
        SELECT t.k INTO hasta FROM (SELECT issue_id AS k FROM issue_assignees WHERE issue_id > desde ORDER BY issue_id LIMIT 2000) t
            ORDER BY t.k DESC LIMIT 1;
        EXIT WHEN hasta IS NULL;
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT issue_id, name FROM issue_assignees
                WHERE issue_id > desde AND issue_id <= hasta AND name_key IS NULL FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE issue_assignees a SET name_key = lower(a.name) FROM libres l WHERE a.issue_id = l.issue_id AND a.name = l.name;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN -- la tanda entera queda pendiente
            hechas := 0;
        END;
        pendientes := ARRAY(SELECT DISTINCT issue_id FROM issue_assignees WHERE issue_id > desde AND issue_id <= hasta AND name_key IS NULL);
        faltan := faltan || pendientes;
        desde := hasta;
        COMMIT;
        IF hechas > 0 OR cardinality(pendientes) = 0 THEN
            ultimo := clock_timestamp();
        END IF;
        PERFORM pg_temp.jighub_relleno_parado('issue_assignees', ultimo);
    END LOOP;
    -- Las que estaban tomadas.
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true);
        EXIT WHEN NOT EXISTS (SELECT 1 FROM issue_assignees WHERE issue_id = ANY (faltan) AND name_key IS NULL);
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT issue_id, name FROM issue_assignees
                WHERE issue_id = ANY (faltan) AND name_key IS NULL LIMIT 2000 FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE issue_assignees a SET name_key = lower(a.name) FROM libres l WHERE a.issue_id = l.issue_id AND a.name = l.name;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            hechas := 0;
        END;
        COMMIT;
        IF hechas > 0 THEN
            ultimo := clock_timestamp();
        ELSE
            PERFORM pg_temp.jighub_relleno_parado('issue_assignees', ultimo);
            PERFORM pg_sleep(0.5);
            COMMIT;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- Un proyecto puede tener muchísimos: aquí la tanda se corta por la clave entera, no por proyecto.
-- +goose StatementBegin
DO $$
DECLARE
    p0 uuid := '00000000-0000-0000-0000-000000000000';
    n0 integer := 0;
    q0 text := '';
    p1 uuid;
    n1 integer;
    q1 text;
    faltan uuid[] := '{}';
    pendientes uuid[];
    hechas bigint;
    ultimo timestamptz := clock_timestamp(); -- la última vez que avanzó
BEGIN
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true);
        SELECT t.project_id, t.number, t.name INTO p1, n1, q1 FROM (SELECT project_id, number, name FROM proposal_assignees
            WHERE (project_id, number, name) > (p0, n0, q0) ORDER BY project_id, number, name LIMIT 2000) t
            ORDER BY t.project_id DESC, t.number DESC, t.name DESC LIMIT 1;
        EXIT WHEN NOT FOUND;
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT project_id, number, name FROM proposal_assignees
                WHERE (project_id, number, name) > (p0, n0, q0) AND (project_id, number, name) <= (p1, n1, q1) AND name_key IS NULL
                FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE proposal_assignees a SET name_key = lower(a.name) FROM libres l
                WHERE a.project_id = l.project_id AND a.number = l.number AND a.name = l.name;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            hechas := 0;
        END;
        pendientes := ARRAY(SELECT DISTINCT project_id FROM proposal_assignees
            WHERE (project_id, number, name) > (p0, n0, q0) AND (project_id, number, name) <= (p1, n1, q1) AND name_key IS NULL);
        faltan := faltan || pendientes;
        p0 := p1;
        n0 := n1;
        q0 := q1;
        COMMIT;
        IF hechas > 0 OR cardinality(pendientes) = 0 THEN
            ultimo := clock_timestamp();
        END IF;
        PERFORM pg_temp.jighub_relleno_parado('proposal_assignees', ultimo);
    END LOOP;
    -- Las que estaban tomadas.
    LOOP
        PERFORM set_config('jighub.bypass', 'on', true);
        EXIT WHEN NOT EXISTS (SELECT 1 FROM proposal_assignees WHERE project_id = ANY (faltan) AND name_key IS NULL);
        hechas := 0;
        BEGIN
            WITH libres AS MATERIALIZED (SELECT project_id, number, name FROM proposal_assignees
                WHERE project_id = ANY (faltan) AND name_key IS NULL LIMIT 2000 FOR NO KEY UPDATE SKIP LOCKED)
            UPDATE proposal_assignees a SET name_key = lower(a.name) FROM libres l
                WHERE a.project_id = l.project_id AND a.number = l.number AND a.name = l.name;
            GET DIAGNOSTICS hechas = ROW_COUNT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            hechas := 0;
        END;
        COMMIT;
        IF hechas > 0 THEN
            ultimo := clock_timestamp();
        ELSE
            PERFORM pg_temp.jighub_relleno_parado('proposal_assignees', ultimo);
            PERFORM pg_sleep(0.5);
            COMMIT;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS issues_author_key_idx;
CREATE INDEX CONCURRENTLY issues_author_key_idx ON issues (project_id, author_key);
DROP INDEX CONCURRENTLY IF EXISTS issue_assignees_name_key_idx;
CREATE INDEX CONCURRENTLY issue_assignees_name_key_idx ON issue_assignees (name_key, issue_id);
DROP INDEX CONCURRENTLY IF EXISTS proposal_assignees_name_key_idx;
CREATE INDEX CONCURRENTLY proposal_assignees_name_key_idx ON proposal_assignees (name_key, project_id, number);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS proposal_assignees_name_key_idx;
DROP INDEX CONCURRENTLY IF EXISTS issue_assignees_name_key_idx;
DROP INDEX CONCURRENTLY IF EXISTS issues_author_key_idx;
