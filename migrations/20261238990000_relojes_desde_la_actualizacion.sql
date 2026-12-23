-- Los trabajos por reloj nuevos cuentan lo que ya había desde la actualización, no desde que se creó: sin esto, el primer
-- arranque avisa de golpe de todo lo antiguo (un aviso y un correo por organización de más de 90 días, un recordatorio por
-- pedido de despliegue sin decidir y un queue.unmatched por tarea parada en la cola).
-- jighub:compatible: solo rellena columnas y tablas que el binario anterior no lee ni escribe.

-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);
-- Revisión de accesos: el primer recordatorio, a los 90 días de actualizar.
INSERT INTO org_access_reviews (org_id, reminded_at) SELECT id, now() FROM organizations
ON CONFLICT (org_id) DO NOTHING;
-- Despliegues sin decidir: el primer recordatorio, un día después de actualizar.
UPDATE deployments SET reminded_at = now() WHERE state = 'pedido' AND reminded_at IS NULL;
-- Cola de agentes: lo que ya esperaba se da por contado; si alguien puede tomarlo y vuelve a quedarse sin nadie, se avisa.
UPDATE issue_queue SET unmatched_told = now() WHERE unmatched_told IS NULL;
SELECT set_config('jighub.bypass', 'off', true);

-- +goose Down
-- No se deshace: son marcas de «ya contado».
SELECT 1;
