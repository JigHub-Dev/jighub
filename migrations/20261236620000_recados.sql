-- Recados (docs/diseno/RECADOS.md): algo corto que una persona le dice a un agente que está trabajando («deja eso», «usa la otra
-- librería»). Lo recibe solo, acusa recibo y caduca. No concede nada: es un texto que se entrega.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE agent_errands (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    account      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta con que trabaja quien lo recibe
    agent        text NOT NULL CHECK (char_length(agent) BETWEEN 1 AND 100), -- el nombre con que trabaja
    issue_number integer,                                               -- se mandó a quien tenía tomado este issue
    body         text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 500),
    hidden       boolean NOT NULL DEFAULT false,                        -- se quitó texto oculto
    author       uuid REFERENCES users (id) ON DELETE SET NULL,         -- la persona que lo manda
    author_name  text NOT NULL,
    relation     text NOT NULL CHECK (relation IN ('responsable', 'gestiona')),
    via_token    boolean NOT NULL DEFAULT false,                        -- se mandó con un token, no desde la web
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    delivered_at timestamptz,                                           -- la primera vez que se le entregó
    sent_at      timestamptz,                                           -- la última
    read_at      timestamptz                                            -- el acuse
);
CREATE INDEX agent_errands_project ON agent_errands (project_id, created_at);
CREATE INDEX agent_errands_unread ON agent_errands (account, lower(agent)) WHERE read_at IS NULL;
CREATE INDEX agent_errands_author ON agent_errands (author) WHERE author IS NOT NULL;
SELECT jighub_rls_aplicar('agent_errands', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('agent_errands');
DROP TABLE agent_errands;
