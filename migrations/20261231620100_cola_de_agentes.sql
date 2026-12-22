-- La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md): los issues que una persona puso a propósito para que un
-- agente pida «el siguiente». Una fila por issue en la cola; libre si holder está vacío.
-- Lo que saca de la cola o devuelve a ella vive aquí, en disparadores, porque se cierra, se renombra y se desasigna desde muchos
-- sitios (web, API, lands, lotes, traslados, bajas de cuenta).
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE issue_queue (
    issue_id        uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    priority        smallint NOT NULL DEFAULT 0 CHECK (priority BETWEEN -1 AND 1), -- alta 1, normal 0, baja -1
    -- El título o la descripción cambiaron después de ponerlo: no sale hasta que una persona lo vuelva a poner.
    changed         boolean NOT NULL DEFAULT false,
    added_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    added_at        timestamptz NOT NULL DEFAULT now(),
    holder          text NOT NULL DEFAULT '',                              -- nombre del agente que lo tiene
    holder_user     uuid REFERENCES users (id) ON DELETE SET NULL,         -- la cuenta del token con que lo tomó
    holder_owner    uuid,                                                  -- quien responde (persona u organización): para el tope
    holder_assigned boolean NOT NULL DEFAULT false,                        -- la asignación la puso la cola: al volver, se quita
    taken_at        timestamptz,
    expires_at      timestamptz,
    released_by     text NOT NULL DEFAULT '', -- quién lo soltó: no se le vuelve a dar
    release_reason  text NOT NULL DEFAULT '' CHECK (char_length(release_reason) <= 200),
    released_at     timestamptz,
    CHECK ((holder = '') = (expires_at IS NULL))
);
CREATE INDEX issue_queue_order ON issue_queue (project_id, priority DESC, added_at);
SELECT jighub_rls_aplicar('issue_queue', 'project_id', 'projects', 'estricta');

-- Cerrar el issue lo saca de la cola; cambiar su título deja la entrada en espera.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_issue() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state = 'closed' THEN
        DELETE FROM issue_queue WHERE issue_id = NEW.id;
    ELSIF OLD.title IS DISTINCT FROM NEW.title THEN
        UPDATE issue_queue SET changed = true WHERE issue_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo toca la tabla nueva.
CREATE TRIGGER jighub_cola_issue AFTER UPDATE OF state, title ON issues FOR EACH ROW
    WHEN (OLD.state IS DISTINCT FROM NEW.state OR OLD.title IS DISTINCT FROM NEW.title)
    EXECUTE FUNCTION jighub_cola_issue();

-- Lo mismo con la descripción.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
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

-- jighub:compatible: el disparador solo toca la tabla nueva.
CREATE TRIGGER jighub_cola_descripcion AFTER INSERT OR UPDATE OF body ON conv_comments FOR EACH ROW
    WHEN (NEW.role = 'description' AND NEW.subject_kind = 'issue')
    EXECUTE FUNCTION jighub_cola_descripcion();

-- Quitar a mano al agente que lo tiene (o borrar su cuenta) devuelve el issue a la cola.
-- +goose StatementBegin
CREATE FUNCTION jighub_cola_asignado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL,
        expires_at = NULL, released_by = OLD.name, release_reason = 'se quitó la asignación', released_at = now()
    WHERE issue_id = OLD.issue_id AND lower(holder) = lower(OLD.name);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo toca la tabla nueva.
CREATE TRIGGER jighub_cola_asignado AFTER DELETE ON issue_assignees FOR EACH ROW EXECUTE FUNCTION jighub_cola_asignado();

-- +goose Down
DROP TRIGGER jighub_cola_asignado ON issue_assignees;
DROP FUNCTION jighub_cola_asignado();
DROP TRIGGER jighub_cola_descripcion ON conv_comments;
DROP FUNCTION jighub_cola_descripcion();
DROP TRIGGER jighub_cola_issue ON issues;
DROP FUNCTION jighub_cola_issue();
SELECT jighub_rls_quitar('issue_queue');
DROP TABLE issue_queue;
