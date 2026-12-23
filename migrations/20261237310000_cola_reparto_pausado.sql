-- Pausar el reparto de la cola de un proyecto (docs/diseno/COLA-DE-AGENTES.md, «Pausar el reparto»): nadie toma más y lo ya
-- tomado se termina. Va con el plazo y los topes; sin fila de ajustes, pausar la crea con los de fábrica.
-- jighub:compatible: columnas nuevas nulas o con valor por omisión; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue_settings
    ADD COLUMN paused_at    timestamptz,
    ADD COLUMN paused_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN pause_reason text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE issue_queue_settings DROP COLUMN paused_at, DROP COLUMN paused_by, DROP COLUMN pause_reason;
