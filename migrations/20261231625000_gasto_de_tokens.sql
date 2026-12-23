-- +goose Up
-- Gasto de tokens de los agentes (docs/API.md «Gasto de tokens»). Lo manda cada persona o su agente, porque el dato está
-- en su máquina: es voluntario y quien lo envió lo puede borrar. Solo cifras y nombres cortos de modelo, clave y tarea.
-- jighub:compatible: una tabla nueva vacía.
CREATE TABLE agent_token_usage (
    project_id         uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    account_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- quien lo envió: sale del token
    key                text NOT NULL CHECK (char_length(key) BETWEEN 1 AND 120),
    day                date NOT NULL,
    model              text NOT NULL CHECK (char_length(model) BETWEEN 1 AND 64),
    input_tokens       bigint NOT NULL CHECK (input_tokens >= 0),
    output_tokens      bigint NOT NULL CHECK (output_tokens >= 0),
    cache_read_tokens  bigint NOT NULL CHECK (cache_read_tokens >= 0),
    cache_write_tokens bigint NOT NULL CHECK (cache_write_tokens >= 0),
    change_tx          bigint CHECK (change_tx > 0),
    proposal           integer CHECK (proposal > 0),
    task               text NOT NULL DEFAULT '' CHECK (char_length(task) <= 64),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, account_id, key)
);
SELECT jighub_rls_aplicar('agent_token_usage', 'project_id', 'projects', 'estricta');
CREATE INDEX agent_token_usage_day ON agent_token_usage (project_id, day);
CREATE INDEX agent_token_usage_change ON agent_token_usage (project_id, change_tx) WHERE change_tx IS NOT NULL;

-- +goose Down
DROP TABLE agent_token_usage;
