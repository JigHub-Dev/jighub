-- El parte del enjambre (docs/diseno/PARTE-DEL-ENJAMBRE.md). Dos cosas que no se podían saber: hasta dónde miró la persona y
-- qué tareas de la cola de agentes se terminaron, porque la fila de issue_queue se borra al cerrar el issue. De lo terminado
-- solo se guardan ids y horas: el nombre se lee de la cuenta.
-- jighub:compatible: columna con valor por defecto, tabla nueva y un disparador que solo escribe en ella; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN report_seen jsonb NOT NULL DEFAULT '{}';

CREATE TABLE issue_queue_done (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_id    uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    holder_user uuid REFERENCES users (id) ON DELETE SET NULL, -- la cuenta del token con que se tomó
    taken_at    timestamptz,
    done_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX issue_queue_done_project ON issue_queue_done (project_id, done_at);
CREATE INDEX issue_queue_done_issue ON issue_queue_done (issue_id);
SELECT jighub_rls_aplicar('issue_queue_done', 'project_id', 'projects', 'estricta');

-- Terminada: la fila sale de la cola teniendo quien la llevaba y con el issue ya cerrado. Sacarla a mano o borrar el issue no cuenta.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_terminada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at)
    SELECT OLD.project_id, i.id, OLD.holder_user, OLD.taken_at FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed';
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo escribe en la tabla nueva.
CREATE TRIGGER jighub_cola_terminada AFTER DELETE ON issue_queue FOR EACH ROW
    WHEN (OLD.holder <> '') EXECUTE FUNCTION jighub_cola_terminada();

-- +goose Down
DROP TRIGGER jighub_cola_terminada ON issue_queue;
DROP FUNCTION jighub_cola_terminada();
SELECT jighub_rls_quitar('issue_queue_done');
DROP TABLE issue_queue_done;
ALTER TABLE notification_prefs DROP COLUMN report_seen;
