-- +goose Up
-- Solo se etiquetan solas las versiones publicadas desde tags_since: una etiqueta de una versión vieja puede publicar un paquete
-- o desplegar en el destino. Los envíos que ya había quedan desde ahora y los nuevos desde que se crean; las anteriores se
-- etiquetan si quien configura el envío lo pide.
ALTER TABLE project_push_mirrors ADD COLUMN tags_since timestamptz NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE project_push_mirrors DROP COLUMN tags_since;
