-- Vuelta atrás automática (docs/diseno/despliegues.md): un entorno puede pedir solo volver a lo que estaba bien cuando un
-- despliegue falla o cuando el verificador revierte un cambio que lleva lo puesto. Apagada en todos.
-- jighub:compatible: una columna nueva con valor por omisión; la versión anterior no la usa.
-- +goose Up
ALTER TABLE environments ADD COLUMN auto_rollback boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE environments DROP COLUMN auto_rollback;
