-- Cuánto costó un issue (docs/diseno/COLA-DE-AGENTES.md, «Cuánto costó»). De lo terminado faltaban dos datos que se iban con
-- la fila de issue_queue: con qué nombre se tenía y cuándo se puso en la cola. Lo terminado antes de esto se queda sin ellos.
-- jighub:compatible: dos columnas con valor por defecto o nulas y el mismo disparador, que las rellena; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue_done ADD COLUMN holder text NOT NULL DEFAULT '';
ALTER TABLE issue_queue_done ADD COLUMN added_at timestamptz;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_terminada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at, holder, added_at)
    SELECT OLD.project_id, i.id, OLD.holder_user, OLD.taken_at, OLD.holder, OLD.added_at FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed';
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_terminada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at)
    SELECT OLD.project_id, i.id, OLD.holder_user, OLD.taken_at FROM issues i WHERE i.id = OLD.issue_id AND i.state = 'closed';
    RETURN NULL;
END $$;
-- +goose StatementEnd
ALTER TABLE issue_queue_done DROP COLUMN holder, DROP COLUMN added_at;
