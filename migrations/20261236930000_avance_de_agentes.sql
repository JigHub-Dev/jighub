-- En qué va cada agente (docs/diseno/AVANCE-DE-AGENTES.md): la línea corta que dice de sí mismo y si está atascado. Una fila por
-- cuenta y nombre en cada proyecto; caduca sola. No es prueba de vida: nada la mira para retener ni alargar una toma.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE agent_progress (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    account     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta con que lo dijo
    agent       text NOT NULL CHECK (char_length(agent) BETWEEN 1 AND 100), -- el nombre con que trabaja
    line        text NOT NULL CHECK (char_length(line) <= 100),
    stuck       boolean NOT NULL DEFAULT false,
    hidden      boolean NOT NULL DEFAULT false,                        -- se quitó texto oculto
    said_at     timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    stuck_since timestamptz                                            -- desde cuándo dice que está atascado
);
CREATE UNIQUE INDEX agent_progress_who ON agent_progress (project_id, account, lower(agent));
CREATE INDEX agent_progress_stuck ON agent_progress (project_id, expires_at) WHERE stuck;
CREATE INDEX agent_progress_account ON agent_progress (account);
SELECT jighub_rls_aplicar('agent_progress', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('agent_progress');
DROP TABLE agent_progress;
