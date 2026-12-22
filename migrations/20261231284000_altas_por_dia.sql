-- +goose Up
-- Los proyectos que cada persona ha hecho escribir en jig en las últimas 24 horas (crear, importar, derivar): su cupo diario.
-- Borrar un proyecto no quita su fila: cada borrado deja un respaldo que no cuenta en el espacio.
CREATE TABLE project_creations (
    ref        uuid PRIMARY KEY,
    subject    uuid NOT NULL, -- la persona (un agente cuenta contra su responsable) o la organización que responde de un agente
    created_at timestamptz NOT NULL
);
CREATE INDEX project_creations_subject ON project_creations (subject, created_at);

-- +goose Down
DROP TABLE project_creations;
