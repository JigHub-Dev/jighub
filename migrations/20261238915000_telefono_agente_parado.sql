-- +goose Up
-- El teléfono avisa también del agente que lleva rato sin actividad (tipo «parado»), con su interruptor por dispositivo
-- (docs/diseno/telefono.md).
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la lee ni la escribe.
ALTER TABLE push_devices
    ADD COLUMN agent_idle boolean NOT NULL DEFAULT true; -- un agente tuyo parece parado

-- +goose Down
ALTER TABLE push_devices DROP COLUMN agent_idle;
