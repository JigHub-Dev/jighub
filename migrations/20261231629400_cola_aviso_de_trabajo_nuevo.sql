-- Aviso de trabajo nuevo en la cola de agentes (docs/diseno/COLA-DE-AGENTES.md): lo enciende cada persona; apagado de partida.
-- jighub:compatible: columna con valor por omisión; la versión anterior no la nombra.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN queue_new boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN queue_new;
