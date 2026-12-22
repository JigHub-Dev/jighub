-- +goose NO TRANSACTION
-- trunk_index_carril guardaba el carril entero: un nombre de agente de unos miles de bytes (jig no lo limita cuando viene del
-- mensaje de un commit de Git) no cabe en una clave de índice, el INSERT fallaba y el tronco de ese proyecto dejaba de
-- indexarse. El índice nuevo deja fuera los carriles que no pueden ser el nombre de nadie; FirstLaneLand repite la condición.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_carril_corto;
CREATE INDEX CONCURRENTLY trunk_index_carril_corto ON trunk_index (project_id, (lower(split_part(agent, '/', 1))), landed_at)
    WHERE octet_length(split_part(agent, '/', 1)) <= 1000;
-- jighub:compatible: la versión anterior solo lo usa para leer; sin él su consulta sigue dando lo mismo.
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_carril;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_carril_corto;
