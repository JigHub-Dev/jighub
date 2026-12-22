-- +goose NO TRANSACTION
-- Topes por agente (docs/diseno/TOPES-DE-AGENTES.md): quien responde por un agente le pone cambios por hora y archivos por
-- cambio. Una fila por agente; es de su cuenta, no de una organización (tabla global, como api_tokens).
-- jighub:compatible: tabla e índice nuevos; el binario anterior no los lee ni los escribe.
-- +goose Up
CREATE TABLE IF NOT EXISTS agent_limits (
    agent_id   uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    per_hour   integer CHECK (per_hour BETWEEN 1 AND 1000),      -- NULL: sin tope
    max_files  integer CHECK (max_files BETWEEN 1 AND 20000),    -- NULL: sin tope
    files_from timestamptz NOT NULL DEFAULT now(),               -- desde cuándo se miran los cambios grandes
    resumed_at timestamptz,                                      -- la última vez que alguien lo reanudó
    set_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (per_hour IS NOT NULL OR max_files IS NOT NULL)
);
-- Contar los cambios de un agente en todos los proyectos sin recorrer el tronco entero.
CREATE INDEX CONCURRENTLY IF NOT EXISTS trunk_index_agent_time ON trunk_index (agent, landed_at DESC) WHERE kind = 'land';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_agent_time;
DROP TABLE IF EXISTS agent_limits;
