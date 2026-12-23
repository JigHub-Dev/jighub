-- +goose Up
-- Cortacircuitos de la cola de agentes (docs/diseno/CORTACIRCUITOS.md): la cola deja de dar tareas nuevas a un agente al que
-- le revirtieron muchos cambios en poco tiempo, hasta que una persona lo vuelve a habilitar.
-- jighub:compatible: tablas nuevas; el binario anterior no las lee ni las escribe.

-- El ajuste que pone quien mantiene. Sin fila está apagado.
CREATE TABLE queue_breakers (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    reverts    integer NOT NULL CHECK (reverts BETWEEN 1 AND 50),
    hours      integer NOT NULL CHECK (hours BETWEEN 1 AND 168),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('queue_breakers', 'project_id', 'projects', 'estricta');

-- Una fila cada vez que salta: abierta hasta que una persona lo vuelve a habilitar (lifted_at). Las cerradas se conservan:
-- lo revertido antes de habilitarlo no vuelve a contar.
CREATE TABLE queue_breaker_stops (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    agent       text NOT NULL,                                        -- el nombre con que trabaja
    agent_user  uuid REFERENCES users (id) ON DELETE SET NULL,        -- su cuenta, si la tiene
    responsible uuid REFERENCES users (id) ON DELETE SET NULL,        -- la persona que responde por él, si es una
    txs         bigint[] NOT NULL,                                    -- los @N revertidos que lo hicieron saltar
    hours       integer NOT NULL,
    stopped_at  timestamptz NOT NULL,
    noticed_at  timestamptz,                                          -- nulo: falta avisar
    lifted_at   timestamptz,
    lifted_by   uuid REFERENCES users (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX queue_breaker_stops_open ON queue_breaker_stops (project_id, lower(agent)) WHERE lifted_at IS NULL;
CREATE INDEX queue_breaker_stops_agent ON queue_breaker_stops (project_id, lower(agent));
SELECT jighub_rls_aplicar('queue_breaker_stops', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('queue_breaker_stops');
DROP TABLE queue_breaker_stops;
SELECT jighub_rls_quitar('queue_breakers');
DROP TABLE queue_breakers;
