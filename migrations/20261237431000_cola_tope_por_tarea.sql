-- Tope de tokens declarados y de tiempo por tarea de la cola (docs/diseno/COLA-DE-AGENTES.md, «Tope por tarea»). Va en tabla
-- aparte para que lo gastado sobreviva a que un cambio cierre el issue y vuelva a la cola al revertirse.
-- jighub:compatible: tabla y funciones nuevas; los disparadores solo escriben en ella y sin fila no hacen nada.
-- +goose Up
CREATE TABLE issue_queue_caps (
    issue_id      uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    max_tokens    bigint  NOT NULL DEFAULT 0 CHECK (max_tokens BETWEEN 0 AND 1000000000000000), -- declarados; 0 sin tope
    max_minutes   integer NOT NULL DEFAULT 0 CHECK (max_minutes BETWEEN 0 AND 43200),           -- tomada; 0 sin tope
    take_away     boolean NOT NULL DEFAULT false, -- al pasarse se le quita y cuenta un intento
    for_plan      boolean NOT NULL DEFAULT false, -- lo heredan las tareas que cuelgan de este issue
    take_tokens   bigint  NOT NULL DEFAULT 0 CHECK (take_tokens >= 0),   -- declarados en la toma en curso
    spent_tokens  bigint  NOT NULL DEFAULT 0 CHECK (spent_tokens >= 0),  -- y en las anteriores
    spent_seconds bigint  NOT NULL DEFAULT 0 CHECK (spent_seconds >= 0), -- tiempo tomada en las anteriores
    told_at       timestamptz,
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX issue_queue_caps_project ON issue_queue_caps (project_id);
SELECT jighub_rls_aplicar('issue_queue_caps', 'project_id', 'projects', 'estricta');

-- Los segundos que lleva: los de tomas anteriores y los de la de ahora (taken nulo: está libre).
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_segundos(spent bigint, taken timestamptz, at timestamptz) RETURNS bigint LANGUAGE sql IMMUTABLE AS $$
    SELECT spent + GREATEST(0, floor(extract(epoch FROM at - taken)))::bigint
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_cola_pasada(max_tokens bigint, tokens bigint, max_minutes integer, seconds bigint) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT (max_tokens > 0 AND tokens >= max_tokens) OR (max_minutes > 0 AND seconds >= max_minutes * 60::bigint)
$$;
-- +goose StatementEnd

-- Al acabar una toma, por el camino que sea, lo suyo pasa a lo gastado.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_tope_cerrar_toma() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    hasta timestamptz := now();
BEGIN
    IF TG_OP = 'UPDATE' THEN
        hasta := COALESCE(NEW.released_at, hasta);
    END IF;
    UPDATE issue_queue_caps SET spent_seconds = jighub_cola_segundos(spent_seconds, OLD.taken_at, hasta),
        spent_tokens = LEAST(spent_tokens + take_tokens, 1000000000000000), take_tokens = 0
    WHERE issue_id = OLD.issue_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER jighub_cola_tope_soltada AFTER UPDATE OF holder ON issue_queue FOR EACH ROW
    WHEN (OLD.holder <> '' AND NEW.holder = '') EXECUTE FUNCTION jighub_cola_tope_cerrar_toma();
CREATE TRIGGER jighub_cola_tope_fuera AFTER DELETE ON issue_queue FOR EACH ROW
    WHEN (OLD.holder <> '') EXECUTE FUNCTION jighub_cola_tope_cerrar_toma();

-- Lo que entra en la cola sin tope propio toma el del plan del que cuelga (el antecesor más cercano que lo tenga).
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_tope_heredar(hija uuid) RETURNS void LANGUAGE sql SET search_path FROM CURRENT AS $$
    INSERT INTO issue_queue_caps (issue_id, project_id, max_tokens, max_minutes, take_away)
    SELECT q.issue_id, q.project_id, c.max_tokens, c.max_minutes, c.take_away
    FROM issue_queue q
    JOIN LATERAL (
        WITH RECURSIVE arriba (id, nivel) AS (
            SELECT p.parent_id, 1 FROM issue_parents p WHERE p.child_id = q.issue_id
            UNION ALL
            SELECT p.parent_id, a.nivel + 1 FROM issue_parents p JOIN arriba a ON p.child_id = a.id WHERE a.nivel < 10
        )
        SELECT x.max_tokens, x.max_minutes, x.take_away FROM arriba a JOIN issue_queue_caps x ON x.issue_id = a.id
        WHERE x.for_plan AND x.project_id = q.project_id AND (x.max_tokens > 0 OR x.max_minutes > 0)
        ORDER BY a.nivel LIMIT 1
    ) c ON true
    WHERE q.issue_id = hija
    ON CONFLICT (issue_id) DO NOTHING
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_cola_tope_al_poner() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM jighub_cola_tope_heredar(NEW.issue_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_cola_tope_al_colgar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM jighub_cola_tope_heredar(NEW.child_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Diferido: al confirmar ya está colgado del padre, se cree en el orden que se cree.
CREATE CONSTRAINT TRIGGER jighub_cola_tope_al_poner AFTER INSERT ON issue_queue DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION jighub_cola_tope_al_poner();
CREATE TRIGGER jighub_cola_tope_al_colgar AFTER INSERT ON issue_parents FOR EACH ROW EXECUTE FUNCTION jighub_cola_tope_al_colgar();

-- +goose Down
DROP TRIGGER jighub_cola_tope_al_colgar ON issue_parents;
DROP TRIGGER jighub_cola_tope_al_poner ON issue_queue;
DROP TRIGGER jighub_cola_tope_fuera ON issue_queue;
DROP TRIGGER jighub_cola_tope_soltada ON issue_queue;
DROP FUNCTION jighub_cola_tope_al_colgar();
DROP FUNCTION jighub_cola_tope_al_poner();
DROP FUNCTION jighub_cola_tope_heredar(uuid);
DROP FUNCTION jighub_cola_tope_cerrar_toma();
DROP FUNCTION jighub_cola_pasada(bigint, bigint, integer, bigint);
DROP FUNCTION jighub_cola_segundos(bigint, timestamptz, timestamptz);
DROP TABLE issue_queue_caps;
