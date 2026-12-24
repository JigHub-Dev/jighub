-- Topes por agente sin depender de que el índice del tronco vaya al día (internal/topesagente).
-- jighub:compatible: dos tablas nuevas; el binario anterior no las lee ni las escribe.
-- +goose Up
-- En qué proyectos pudo entrar un agente con tope: allí se mira en jig lo que el índice todavía no tiene. La fila se quita
-- cuando su token ya caducó y el índice alcanzó la punta.
CREATE TABLE IF NOT EXISTS agent_land_scope (
    agent      text NOT NULL,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    seen_at    timestamptz NOT NULL,
    PRIMARY KEY (agent, project_id)
);
-- Los cambios que el índice tuvo que apartar: entraron igual y cuentan para los topes.
CREATE TABLE IF NOT EXISTS agent_unindexed_lands (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    agent      text NOT NULL,
    files      integer NOT NULL,
    landed_at  timestamptz NOT NULL,
    PRIMARY KEY (project_id, tx)
);
CREATE INDEX IF NOT EXISTS agent_unindexed_lands_agent ON agent_unindexed_lands (agent, landed_at);

-- +goose Down
DROP TABLE IF EXISTS agent_unindexed_lands;
DROP TABLE IF EXISTS agent_land_scope;
