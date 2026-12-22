-- +goose NO TRANSACTION
-- La cuenta de reportes de la cabecera de quien administra mira también los de `seguridad` y `derechos` de los proyectos.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS reports_open_reason_idx;
CREATE INDEX CONCURRENTLY reports_open_reason_idx ON reports (reason) WHERE state = 'abierto';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS reports_open_reason_idx;
