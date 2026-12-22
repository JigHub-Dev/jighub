-- +goose Up
-- De qué proyecto es cada entrega: la carga solo lleva su nombre, que cambia y se reutiliza. Vacío en las pruebas («ping») y
-- en las entregas anteriores, que se siguen reconociendo por el nombre hasta que caducan.
-- jighub:compatible: la versión anterior no escribe la columna y queda nula.
ALTER TABLE webhook_deliveries ADD COLUMN project_id uuid;

-- +goose Down
ALTER TABLE webhook_deliveries DROP COLUMN project_id;
