-- Cuántos cambios tiene cada agente y cada tarea, y cuántos el tronco: la paleta, la página del tronco y la búsqueda los sumaban
-- sobre todo trunk_index en cada visita. Los mantienen disparadores de trunk_index, así que siguen al día también mientras la
-- versión anterior indexe, y con varias instancias. Todo se puede borrar y rehacer desde trunk_index.
-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE trunk_counts (
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind       text   NOT NULL CHECK (kind IN ('total', 'agent', 'task')),
    name_hash  bytea  NOT NULL, -- sha256 del nombre: agent y task no tienen largo máximo y no caben en una clave de índice
    name       text   NOT NULL,
    changes    bigint NOT NULL,
    last_tx    bigint NOT NULL,
    PRIMARY KEY (project_id, kind, name_hash)
);
CREATE INDEX trunk_counts_recent ON trunk_counts (project_id, kind, last_tx DESC);

SELECT jighub_rls_aplicar('trunk_counts', 'project_id', 'projects', 'estricta');

-- Los disparadores corren con el rol y el contexto de quien escribe trunk_index: la seguridad por filas vale igual aquí.
-- El orden de las filas es siempre el mismo, para que dos indexadores a la vez no se abracen.
-- +goose StatementBegin
CREATE FUNCTION jighub_trunk_counts_alta() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO trunk_counts AS c (project_id, kind, name_hash, name, changes, last_tx)
    SELECT n.project_id, v.kind, sha256(convert_to(v.name, 'UTF8')), v.name, count(*), max(n.tx)
    FROM nuevas n
    CROSS JOIN LATERAL (VALUES ('total', ''), ('agent', n.agent), ('task', n.task)) v (kind, name)
    WHERE v.kind <> 'task' OR v.name <> ''
    GROUP BY n.project_id, v.kind, v.name
    ORDER BY n.project_id, v.kind, sha256(convert_to(v.name, 'UTF8'))
    ON CONFLICT (project_id, kind, name_hash) DO UPDATE
        SET changes = c.changes + EXCLUDED.changes, last_tx = greatest(c.last_tx, EXCLUDED.last_tx);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Un @N vuelto a leer con otro agente u otra tarea: sale de la cuenta anterior y entra en la nueva.
-- +goose StatementBegin
CREATE FUNCTION jighub_trunk_counts_cambio() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    r record;
BEGIN
    FOR r IN SELECT * FROM (VALUES ('agent', OLD.agent, NEW.agent), ('task', OLD.task, NEW.task)) v (kind, antes, ahora)
             WHERE v.antes <> v.ahora LOOP
        UPDATE trunk_counts c SET changes = c.changes - 1,
            last_tx = CASE WHEN c.last_tx <> OLD.tx THEN c.last_tx ELSE COALESCE((
                SELECT max(t.tx) FROM trunk_index t
                WHERE t.project_id = OLD.project_id AND CASE r.kind WHEN 'agent' THEN t.agent ELSE t.task END = r.antes), 0) END
        WHERE c.project_id = OLD.project_id AND c.kind = r.kind AND c.name_hash = sha256(convert_to(r.antes, 'UTF8'));
        DELETE FROM trunk_counts c
        WHERE c.project_id = OLD.project_id AND c.kind = r.kind AND c.name_hash = sha256(convert_to(r.antes, 'UTF8')) AND c.changes <= 0;
        IF r.kind = 'agent' OR r.ahora <> '' THEN
            INSERT INTO trunk_counts AS c (project_id, kind, name_hash, name, changes, last_tx)
            VALUES (NEW.project_id, r.kind, sha256(convert_to(r.ahora, 'UTF8')), r.ahora, 1, NEW.tx)
            ON CONFLICT (project_id, kind, name_hash) DO UPDATE
                SET changes = c.changes + 1, last_tx = greatest(c.last_tx, EXCLUDED.last_tx);
        END IF;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_trunk_counts_baja() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE trunk_counts c SET changes = c.changes - d.changes
    FROM (
        SELECT o.project_id, v.kind, sha256(convert_to(v.name, 'UTF8')) AS name_hash, count(*) AS changes
        FROM viejas o
        CROSS JOIN LATERAL (VALUES ('total', ''), ('agent', o.agent), ('task', o.task)) v (kind, name)
        GROUP BY o.project_id, v.kind, v.name
    ) d
    WHERE c.project_id = d.project_id AND c.kind = d.kind AND c.name_hash = d.name_hash;
    DELETE FROM trunk_counts c WHERE c.project_id IN (SELECT o.project_id FROM viejas o) AND c.changes <= 0;
    -- Lo que queda y tenía su último cambio entre los borrados busca el anterior (al desligar un proyecto no queda nada).
    UPDATE trunk_counts c SET last_tx = COALESCE((
        SELECT max(t.tx) FROM trunk_index t
        WHERE t.project_id = c.project_id
          AND (c.kind = 'total' OR (c.kind = 'agent' AND t.agent = c.name) OR (c.kind = 'task' AND t.task = c.name))), 0)
    WHERE (c.project_id, c.last_tx) IN (SELECT o.project_id, o.tx FROM viejas o);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior escribe trunk_index igual; los disparadores solo mantienen una tabla que ella no conoce.
CREATE TRIGGER trunk_counts_alta AFTER INSERT ON trunk_index
    REFERENCING NEW TABLE AS nuevas FOR EACH STATEMENT EXECUTE FUNCTION jighub_trunk_counts_alta();
-- jighub:compatible: igual que el anterior.
CREATE TRIGGER trunk_counts_cambio AFTER UPDATE OF agent, task ON trunk_index
    FOR EACH ROW WHEN (OLD.agent IS DISTINCT FROM NEW.agent OR OLD.task IS DISTINCT FROM NEW.task)
    EXECUTE FUNCTION jighub_trunk_counts_cambio();
-- jighub:compatible: igual que el anterior.
CREATE TRIGGER trunk_counts_baja AFTER DELETE ON trunk_index
    REFERENCING OLD TABLE AS viejas FOR EACH STATEMENT EXECUTE FUNCTION jighub_trunk_counts_baja();

-- Los disparadores ya bloquean las escrituras de trunk_index hasta el final de la migración: nada entra entre ellos y la suma.
INSERT INTO trunk_counts (project_id, kind, name_hash, name, changes, last_tx)
SELECT n.project_id, v.kind, sha256(convert_to(v.name, 'UTF8')), v.name, count(*), max(n.tx)
FROM trunk_index n
CROSS JOIN LATERAL (VALUES ('total', ''), ('agent', n.agent), ('task', n.task)) v (kind, name)
WHERE v.kind <> 'task' OR v.name <> ''
GROUP BY n.project_id, v.kind, v.name;

-- +goose Down
DROP TRIGGER trunk_counts_baja ON trunk_index;
DROP TRIGGER trunk_counts_cambio ON trunk_index;
DROP TRIGGER trunk_counts_alta ON trunk_index;
DROP FUNCTION jighub_trunk_counts_baja();
DROP FUNCTION jighub_trunk_counts_cambio();
DROP FUNCTION jighub_trunk_counts_alta();
SELECT jighub_rls_quitar('trunk_counts');
DROP TABLE trunk_counts;
