-- Plazo y topes de las preguntas de los agentes, por proyecto (docs/diseno/PREGUNTAS-DE-AGENTES.md). Sin fila, los de fábrica.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE agent_question_settings (
    project_id    uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    ttl_hours     integer NOT NULL CHECK (ttl_hours BETWEEN 1 AND 720),
    per_agent     integer NOT NULL CHECK (per_agent BETWEEN 1 AND 50),
    per_owner     integer NOT NULL CHECK (per_owner BETWEEN 1 AND 150),
    per_project   integer NOT NULL CHECK (per_project BETWEEN 1 AND 150),
    per_day_owner integer NOT NULL CHECK (per_day_owner BETWEEN 1 AND 1000),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('agent_question_settings', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('agent_question_settings');
DROP TABLE agent_question_settings;
