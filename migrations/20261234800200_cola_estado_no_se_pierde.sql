-- El estado de trabajo guardado (20261234600000) no se pierde si una persona quita a mano la asignación: antes de liberar pasa a
-- un intento «retirado», que no gasta intento y llega a quien lo tome. Al traspasar el proyecto, el de lo que se libera no viaja
-- a la organización nueva (docs/diseno/COLA-DE-AGENTES.md, «Estado de trabajo»).
-- jighub:compatible: la misma función del disparador, que además apunta el intento, y un disparador que solo vacía columnas que
-- la versión anterior no nombra.
-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_asignado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Borrando el issue o el proyecto, la asignación cae en cascada cuando su fila ya no está: los JOIN no dan ninguna.
    INSERT INTO issue_queue_attempts (project_id, issue_id, agent, written_by, outcome, tried, why, remaining, jig_where, hidden,
        taken_at, ended_at)
    SELECT q.project_id, q.issue_id, q.holder, (SELECT u.id FROM users u WHERE u.id = q.holder_user), 'retirado', q.progress_done,
        'se quitó la asignación', q.progress_remaining, q.progress_where, q.progress_hidden, q.taken_at, now()
    FROM issue_queue q JOIN issues i ON i.id = q.issue_id JOIN projects p ON p.id = q.project_id
    WHERE q.issue_id = OLD.issue_id AND lower(q.holder) = lower(OLD.name)
      AND (q.progress_done <> '' OR q.progress_remaining <> '' OR q.progress_where <> '');
    UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL,
        expires_at = NULL, released_by = OLD.name, release_reason = 'se quitó la asignación', released_at = now(),
        progress_done = '', progress_remaining = '', progress_where = '', progress_hidden = false, progress_at = NULL
    WHERE issue_id = OLD.issue_id AND lower(holder) = lower(OLD.name);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- El traspaso libera lo que tenían los agentes de la organización de origen antes de cambiar el proyecto de organización. Lo que
-- apuntaron es nota de trabajo de esa organización: la nueva no lo recibe.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_estado_no_viaja() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE issue_queue SET progress_done = '', progress_remaining = '', progress_where = '', progress_hidden = false, progress_at = NULL
    WHERE project_id = NEW.id AND holder = '' AND progress_at IS NOT NULL;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo vacía el estado guardado de lo libre, que la versión anterior no lee.
CREATE TRIGGER jighub_cola_estado_no_viaja BEFORE UPDATE OF org_id ON projects FOR EACH ROW
    WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id)
    EXECUTE FUNCTION jighub_cola_estado_no_viaja();

-- +goose Down
DROP TRIGGER jighub_cola_estado_no_viaja ON projects;
DROP FUNCTION jighub_cola_estado_no_viaja();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_asignado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL,
        expires_at = NULL, released_by = OLD.name, release_reason = 'se quitó la asignación', released_at = now()
    WHERE issue_id = OLD.issue_id AND lower(holder) = lower(OLD.name);
    RETURN NULL;
END $$;
-- +goose StatementEnd
