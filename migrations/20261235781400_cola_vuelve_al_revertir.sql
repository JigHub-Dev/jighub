-- Un issue de la cola que se cerró porque su cambio entró y se reabre porque ese cambio se revirtió vuelve a la cola solo
-- (docs/diseno/COLA-DE-AGENTES.md, «Vuelve solo»). Aquí queda lo que tenía en la cola al cerrarlo un cambio, y solo mientras
-- siga ese cierre: cualquier cambio de estado del issue lo olvida. Lo cerrado a mano o sacado de la cola no deja fila.
-- jighub:compatible: tabla nueva, un disparador que solo escribe en ella y dos funciones de la cola que además la mantienen; el
-- binario anterior no la nombra.
-- +goose Up
CREATE TABLE issue_queue_closed (
    issue_id        uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    priority        smallint NOT NULL,
    needs           text[] NOT NULL,
    folders         text[] NOT NULL,
    size            smallint NOT NULL,
    level           smallint NOT NULL,
    manual_rank     integer,
    added_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    added_at        timestamptz NOT NULL,
    tries           smallint NOT NULL,
    relays          smallint NOT NULL,
    changed         boolean NOT NULL, -- su texto cambió desde que una persona lo puso: al volver sigue sin repartirse
    held            boolean NOT NULL, -- lo tenía un agente: cuál, en la fila de issue_queue_done con la misma hora
    holder_assigned boolean NOT NULL, -- la asignación la puso la cola: al volver, se quita
    closed_at       timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('issue_queue_closed', 'project_id', 'projects', 'estricta');

-- La fila sale de la cola porque un cambio cerró el issue (`closed_by_tx`). A mano no lo lleva.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_cerrada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_closed (issue_id, project_id, priority, needs, folders, size, level, manual_rank, added_by, added_at,
        tries, relays, changed, held, holder_assigned)
    SELECT OLD.issue_id, OLD.project_id, OLD.priority, OLD.needs, OLD.folders, OLD.size, OLD.level, OLD.manual_rank, OLD.added_by,
        OLD.added_at, OLD.tries, OLD.relays, OLD.changed, OLD.holder <> '', OLD.holder_assigned
    FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed' AND i.closed_by_tx IS NOT NULL
    ON CONFLICT (issue_id) DO NOTHING;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo escribe en la tabla nueva.
CREATE TRIGGER jighub_cola_cerrada AFTER DELETE ON issue_queue FOR EACH ROW EXECUTE FUNCTION jighub_cola_cerrada();

-- Cerrar el issue lo saca de la cola; cambiar de estado olvida lo de un cierre anterior; cambiar el título deja en espera la
-- entrada y lo guardado.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_issue() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.state IS DISTINCT FROM NEW.state THEN
        DELETE FROM issue_queue_closed WHERE issue_id = NEW.id;
        IF NEW.state = 'closed' THEN
            DELETE FROM issue_queue WHERE issue_id = NEW.id;
        END IF;
    END IF;
    IF OLD.title IS DISTINCT FROM NEW.title THEN
        UPDATE issue_queue SET changed = true WHERE issue_id = NEW.id;
        UPDATE issue_queue_closed SET changed = true WHERE issue_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Lo mismo con la descripción: quien abrió un issue puede reescribirlo cerrado por un cambio, y ese texto nadie lo aprobó.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.body IS NOT DISTINCT FROM NEW.body THEN
            RETURN NULL;
        END IF;
    END IF;
    UPDATE issue_queue q SET changed = true FROM issues i
    WHERE q.issue_id = i.id AND i.project_id = NEW.project_id AND i.number::text = NEW.subject_key;
    UPDATE issue_queue_closed c SET changed = true FROM issues i
    WHERE c.issue_id = i.id AND i.project_id = NEW.project_id AND i.number::text = NEW.subject_key;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_issue() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state = 'closed' THEN
        DELETE FROM issue_queue WHERE issue_id = NEW.id;
    ELSIF OLD.title IS DISTINCT FROM NEW.title THEN
        UPDATE issue_queue SET changed = true WHERE issue_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.body IS NOT DISTINCT FROM NEW.body THEN
            RETURN NULL;
        END IF;
    END IF;
    UPDATE issue_queue q SET changed = true FROM issues i
    WHERE q.issue_id = i.id AND i.project_id = NEW.project_id AND i.number::text = NEW.subject_key;
    RETURN NULL;
END $$;
-- +goose StatementEnd
DROP TRIGGER jighub_cola_cerrada ON issue_queue;
DROP FUNCTION jighub_cola_cerrada();
SELECT jighub_rls_quitar('issue_queue_closed');
DROP TABLE issue_queue_closed;
