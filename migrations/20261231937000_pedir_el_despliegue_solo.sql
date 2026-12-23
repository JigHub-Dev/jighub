-- +goose Up
-- Entornos que piden solos el despliegue (docs/diseno/despliegues.md): cuando hay un @N verificado nuevo, una versión publicada
-- nueva o algo acaba bien en el entorno anterior. jighub sigue sin ejecutar nada: apunta el pedido. Todo se añade.
ALTER TABLE environments ADD COLUMN auto_request text NOT NULL DEFAULT '' CHECK (auto_request IN ('', 'verde', 'version', 'anterior'));

-- +goose Down
ALTER TABLE environments DROP COLUMN auto_request;
