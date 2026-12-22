-- Preguntas de los agentes (docs/diseno/PREGUNTAS-DE-AGENTES.md): un agente pide una decisión a una persona, sigue o se para,
-- y recoge la respuesta. Una fila por pregunta. «Caducada» se escribe al pasar el plazo (antes de leer y en la pasada de avisos).
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE agent_questions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    agent       text NOT NULL,                                   -- nombre con que trabaja
    asker       uuid REFERENCES users (id) ON DELETE SET NULL,   -- la cuenta del token con que preguntó
    owner       uuid NOT NULL,                                   -- quien responde por el agente (persona u organización)
    question    text NOT NULL CHECK (char_length(question) BETWEEN 1 AND 1000),
    options     text[] NOT NULL DEFAULT '{}' CHECK (cardinality(options) = 0 OR cardinality(options) BETWEEN 2 AND 4),
    issue_id    uuid REFERENCES issues (id) ON DELETE SET NULL,
    path        text NOT NULL DEFAULT '' CHECK (char_length(path) <= 300),
    blocked     boolean NOT NULL DEFAULT false,                  -- el agente está parado por ella
    hidden      boolean NOT NULL DEFAULT false,                  -- se quitó texto oculto de lo que escribió
    state       text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'answered', 'withdrawn', 'expired')),
    answer      text NOT NULL DEFAULT '' CHECK (char_length(answer) <= 2200),
    answered_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    closed_at   timestamptz
);
CREATE INDEX agent_questions_project ON agent_questions (project_id, state, created_at);
CREATE INDEX agent_questions_due ON agent_questions (expires_at) WHERE state = 'waiting';
SELECT jighub_rls_aplicar('agent_questions', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('agent_questions');
DROP TABLE agent_questions;
