-- +goose Up
-- Notas de postmortem de un incidente del verificador. El incidente es de jig (`verify_status`); las notas son de jighub.
-- Solo se añaden: no hay edición ni borrado, para que nadie reescriba en silencio lo que otra persona dejó dicho.
-- Una corrección es una nota nueva. Si la persona se borra, la nota queda con su hora y sin autor (`author_id` nulo).
CREATE TABLE incident_notes (
    id          bigserial PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    incident_id bigint NOT NULL,
    author_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    body        text NOT NULL CHECK (char_length(btrim(body)) BETWEEN 1 AND 20000),
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX incident_notes_incidente ON incident_notes (project_id, incident_id, created_at);

-- +goose Down
DROP TABLE incident_notes;
