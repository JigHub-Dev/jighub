-- +goose Up
-- La galería pública no ordena ni recuenta todos los proyectos en cada visita: lee el orden y los temas ya hechos. Los mantiene la
-- base, en la misma transacción que cambia `projects` o `project_gallery`, venga de donde venga el cambio. No mandan sobre quién
-- ve qué: la página y el total vuelven a mirar `projects` en cada petición (internal/community/galeria.go).
--
-- gallery_order tiene una fila por proyecto y `listed` dice si la galería pública lo puede enseñar. Cada disparador escribe solo
-- sus columnas desde su propia fila (el de `projects`: listed, archived, created_at; el de `project_gallery`: sunk, score,
-- changed_at), así que dos escrituras a la vez no se pisan.
CREATE TABLE gallery_order (
    project_id uuid             PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    listed     boolean          NOT NULL,
    sunk       boolean          NOT NULL DEFAULT true,
    score      double precision NOT NULL DEFAULT 0,
    changed_at timestamptz,
    created_at timestamptz      NOT NULL,
    archived   boolean          NOT NULL
);
CREATE INDEX gallery_order_movimiento_idx ON gallery_order (sunk, score DESC, changed_at DESC NULLS LAST, created_at DESC, project_id) WHERE listed;
CREATE INDEX gallery_order_nuevos_idx ON gallery_order (sunk, created_at DESC, project_id) WHERE listed;

-- Los temas de los proyectos que la galería puede enseñar: en cuántas organizaciones y proyectos está cada uno.
CREATE TABLE gallery_topics (
    topic    text   PRIMARY KEY,
    orgs     bigint NOT NULL,
    projects bigint NOT NULL
);
CREATE INDEX gallery_topics_orden_idx ON gallery_topics (orgs DESC, projects DESC, topic);

-- La misma regla que `publicProject` (internal/community/visibilidad.go).
-- +goose StatementBegin
CREATE FUNCTION jighub_en_galeria(visibility text, doubt bigint, quarantined timestamptz, closed timestamptz) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT visibility = 'public' AND doubt IS NULL AND quarantined IS NULL AND closed IS NULL
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_galeria_proyecto() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    INSERT INTO gallery_order (project_id, listed, archived, created_at)
    VALUES (NEW.id, jighub_en_galeria(NEW.visibility, NEW.jigd_doubt_ms, NEW.quarantined_at, NEW.restore_closed_at),
            NEW.archived_at IS NOT NULL, NEW.created_at)
    ON CONFLICT (project_id) DO UPDATE SET listed = EXCLUDED.listed, archived = EXCLUDED.archived, created_at = EXCLUDED.created_at;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Sin tarjeta en project_gallery vale lo mismo que en la consulta: hundido, sin puntos y sin fecha.
-- +goose StatementBegin
CREATE FUNCTION jighub_galeria_tarjeta() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE gallery_order SET sunk = true, score = 0, changed_at = NULL WHERE project_id = OLD.project_id;
    ELSE
        UPDATE gallery_order SET sunk = NEW.sunk, score = NEW.score, changed_at = NEW.changed_at
         WHERE project_id = NEW.project_id AND (sunk, score, changed_at) IS DISTINCT FROM (NEW.sunk, NEW.score, NEW.changed_at);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Vuelve a contar esos temas. Primero el candado de cada uno, siempre en el mismo orden: quien espera cuenta después, en una
-- sentencia nueva que ya ve lo que confirmó el otro. Con muchos temas de golpe no caben tantos candados y comparar cada proyecto
-- con la lista tarda demasiado: se toma un candado solo para todos, que los demás comparten, y se cuenta la tabla entera. El recuento mira todas las organizaciones, sea cual sea el alcance de la
-- transacción, y lo deja como estaba.
-- +goose StatementBegin
CREATE FUNCTION jighub_galeria_contar(temas text[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
    llave bigint;
    todos bigint := hashtextextended('jighub:galeria-temas:' || current_schema(), 0);
BEGIN
    IF temas IS NULL THEN
        RETURN;
    END IF;
    IF cardinality(temas) > 1000 THEN
        PERFORM pg_advisory_xact_lock(todos);
    ELSE
        PERFORM pg_advisory_xact_lock_shared(todos);
        FOR llave IN SELECT DISTINCT hashtextextended('jighub:galeria-tema:' || current_schema() || ':' || t, 0)
                       FROM unnest(temas) AS t ORDER BY 1 LOOP
            PERFORM pg_advisory_xact_lock(llave);
        END LOOP;
    END IF;
    PERFORM set_config('jighub.bypass', 'on', true);
    IF cardinality(temas) > 1000 THEN
        DELETE FROM gallery_topics;
        INSERT INTO gallery_topics (topic, orgs, projects)
        SELECT t, count(DISTINCT p.org_id), count(*) FROM projects p, unnest(p.topics) AS t
         WHERE jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at)
         GROUP BY t;
    ELSE
        WITH ahora AS (
            SELECT t AS topic, count(DISTINCT p.org_id) AS orgs, count(*) AS projects
              FROM projects p, unnest(p.topics) AS t
             WHERE p.topics && temas AND t = ANY (temas)
               AND jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at)
             GROUP BY t
        ), idos AS (
            DELETE FROM gallery_topics g WHERE g.topic = ANY (temas) AND NOT EXISTS (SELECT 1 FROM ahora a WHERE a.topic = g.topic)
        )
        INSERT INTO gallery_topics (topic, orgs, projects) SELECT topic, orgs, projects FROM ahora
        ON CONFLICT (topic) DO UPDATE SET orgs = EXCLUDED.orgs, projects = EXCLUDED.projects;
    END IF;
    PERFORM set_config('jighub.bypass', antes, true);
END $$;
-- +goose StatementEnd

-- Por sentencia, no por fila: junta los temas de todas las filas que tocó para tomar sus candados de una vez y en orden.
-- +goose StatementBegin
CREATE FUNCTION jighub_galeria_temas() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    temas text[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(DISTINCT t) INTO temas FROM nuevas p, unnest(p.topics) AS t
         WHERE jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at);
    ELSIF TG_OP = 'DELETE' THEN
        SELECT array_agg(DISTINCT t) INTO temas FROM viejas p, unnest(p.topics) AS t
         WHERE jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at);
    ELSE
        -- Con EXECUTE para que se planifique con las filas de cada vez: el plan guardado tras cambiar una fila suelta las
        -- cruza en bucle anidado y un cambio de miles tarda minutos.
        EXECUTE $q$
            SELECT array_agg(DISTINCT t)
              FROM viejas a
              JOIN nuevas b ON b.id = a.id
             CROSS JOIN LATERAL (SELECT jighub_en_galeria(a.visibility, a.jigd_doubt_ms, a.quarantined_at, a.restore_closed_at) AS estaba,
                                        jighub_en_galeria(b.visibility, b.jigd_doubt_ms, b.quarantined_at, b.restore_closed_at) AS esta) v
             CROSS JOIN LATERAL unnest(CASE WHEN v.estaba THEN a.topics END || CASE WHEN v.esta THEN b.topics END) AS t
             WHERE (v.estaba, a.topics, a.org_id) IS DISTINCT FROM (v.esta, b.topics, b.org_id)
        $q$ INTO temas;
    END IF;
    PERFORM jighub_galeria_contar(temas);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Los nombres van detrás de `jighub_enlace_decidido`: al desligar se borra primero la tarjeta y luego se toca el orden, el mismo
-- orden de candados que al rehacer una tarjeta. Sin lista de columnas: `jighub_copia_tope` cambia la visibilidad desde BEFORE y
-- `UPDATE OF visibility` no saltaría.
-- jighub:compatible: no rechaza ni cambia ninguna escritura; solo apunta en tablas que la versión anterior no usa
CREATE TRIGGER jighub_galeria_alta AFTER INSERT ON projects FOR EACH ROW EXECUTE FUNCTION jighub_galeria_proyecto();
-- jighub:compatible: como el anterior
CREATE TRIGGER jighub_galeria_cambio AFTER UPDATE ON projects FOR EACH ROW
    WHEN ((OLD.visibility, OLD.jigd_doubt_ms, OLD.quarantined_at, OLD.restore_closed_at, OLD.archived_at, OLD.created_at)
          IS DISTINCT FROM (NEW.visibility, NEW.jigd_doubt_ms, NEW.quarantined_at, NEW.restore_closed_at, NEW.archived_at, NEW.created_at))
    EXECUTE FUNCTION jighub_galeria_proyecto();
-- jighub:compatible: como el anterior
CREATE TRIGGER jighub_galeria_temas_alta AFTER INSERT ON projects
    REFERENCING NEW TABLE AS nuevas FOR EACH STATEMENT EXECUTE FUNCTION jighub_galeria_temas();
-- jighub:compatible: como el anterior
CREATE TRIGGER jighub_galeria_temas_cambio AFTER UPDATE ON projects
    REFERENCING OLD TABLE AS viejas NEW TABLE AS nuevas FOR EACH STATEMENT EXECUTE FUNCTION jighub_galeria_temas();
-- jighub:compatible: como el anterior
CREATE TRIGGER jighub_galeria_temas_baja AFTER DELETE ON projects
    REFERENCING OLD TABLE AS viejas FOR EACH STATEMENT EXECUTE FUNCTION jighub_galeria_temas();
-- jighub:compatible: como el anterior
CREATE TRIGGER jighub_galeria_tarjeta AFTER INSERT OR UPDATE OR DELETE ON project_gallery
    FOR EACH ROW EXECUTE FUNCTION jighub_galeria_tarjeta();

-- Lo que ya hay. Va detrás de los disparadores: hasta el final de la migración nadie más escribe en esas dos tablas.
SELECT set_config('jighub.bypass', 'on', true);
INSERT INTO gallery_order (project_id, listed, sunk, score, changed_at, created_at, archived)
SELECT p.id, jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at),
       coalesce(g.sunk, true), coalesce(g.score, 0), g.changed_at, p.created_at, p.archived_at IS NOT NULL
  FROM projects p LEFT JOIN project_gallery g ON g.project_id = p.id;
INSERT INTO gallery_topics (topic, orgs, projects)
SELECT t, count(DISTINCT p.org_id), count(*) FROM projects p, unnest(p.topics) AS t
 WHERE jighub_en_galeria(p.visibility, p.jigd_doubt_ms, p.quarantined_at, p.restore_closed_at)
 GROUP BY t;
SELECT set_config('jighub.bypass', 'off', true);

-- +goose Down
DROP TRIGGER jighub_galeria_tarjeta ON project_gallery;
DROP TRIGGER jighub_galeria_temas_baja ON projects;
DROP TRIGGER jighub_galeria_temas_cambio ON projects;
DROP TRIGGER jighub_galeria_temas_alta ON projects;
DROP TRIGGER jighub_galeria_cambio ON projects;
DROP TRIGGER jighub_galeria_alta ON projects;
DROP FUNCTION jighub_galeria_temas();
DROP FUNCTION jighub_galeria_contar(text[]);
DROP FUNCTION jighub_galeria_tarjeta();
DROP FUNCTION jighub_galeria_proyecto();
DROP FUNCTION jighub_en_galeria(text, bigint, timestamptz, timestamptz);
DROP TABLE gallery_topics;
DROP TABLE gallery_order;
