-- +goose Up
-- El teléfono avisa también de las preguntas de los agentes, de los atascados, de las alertas del enjambre y de los topes
-- (docs/diseno/telefono.md), cada cosa con su interruptor por dispositivo.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las lee ni las escribe.
ALTER TABLE push_devices
    ADD COLUMN questions   boolean NOT NULL DEFAULT true, -- un agente te pregunta
    ADD COLUMN agent_stuck boolean NOT NULL DEFAULT true, -- un agente dice que está atascado
    ADD COLUMN swarm_stall boolean NOT NULL DEFAULT true, -- el enjambre se atasca (alertas del proyecto)
    ADD COLUMN limits      boolean NOT NULL DEFAULT true; -- un tope o un presupuesto

-- +goose Down
ALTER TABLE push_devices DROP COLUMN questions, DROP COLUMN agent_stuck, DROP COLUMN swarm_stall, DROP COLUMN limits;
