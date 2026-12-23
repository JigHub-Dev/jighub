-- +goose Up
-- Aviso de que la cola de un proyecto quedó sin tareas (docs/diseno/COLA-DE-AGENTES.md, «Cuando la cola se vacía»): una fila
-- por proyecto dice si hay algo por avisar, de lo terminado se guarda quién lo puso, y el teléfono tiene su interruptor.
-- jighub:compatible: tabla nueva, dos columnas nulas o con valor por defecto y el mismo disparador, que rellena una; el binario anterior no las nombra.

CREATE TABLE issue_queue_drain (
    project_id   uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    armed        boolean NOT NULL,     -- tuvo algo que repartir o tomado y aún no se ha dado por vaciada
    counted_from timestamptz NOT NULL, -- desde cuándo cuenta lo terminado: el vaciado anterior
    empty_since  timestamptz,
    told_at      timestamptz           -- cuándo se avisó por última vez
);
SELECT jighub_rls_aplicar('issue_queue_drain', 'project_id', 'projects', 'estricta');

-- jighub:compatible: columna nula; el disparador de abajo la rellena
ALTER TABLE issue_queue_done ADD COLUMN added_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_terminada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at, holder, added_at, added_by)
    SELECT OLD.project_id, i.id, OLD.holder_user, OLD.taken_at, OLD.holder, OLD.added_at, OLD.added_by
    FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed';
    RETURN NULL;
END $$;
-- +goose StatementEnd

ALTER TABLE push_devices ADD COLUMN queue_drained boolean NOT NULL DEFAULT false; -- la cola de un proyecto quedó sin tareas

-- +goose Down
ALTER TABLE push_devices DROP COLUMN queue_drained;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_terminada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at, holder, added_at)
    SELECT OLD.project_id, i.id, OLD.holder_user, OLD.taken_at, OLD.holder, OLD.added_at FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed';
    RETURN NULL;
END $$;
-- +goose StatementEnd
ALTER TABLE issue_queue_done DROP COLUMN added_by;
SELECT jighub_rls_quitar('issue_queue_drain');
DROP TABLE issue_queue_drain;
