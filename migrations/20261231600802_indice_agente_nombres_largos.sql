-- +goose NO TRANSACTION
-- trunk_index_agent_time (20261231620300) metía el nombre de agente entero en la clave: uno de unos miles de bytes (jig no lo
-- limita cuando viene del mensaje de un commit de Git) no cabe, el INSERT fallaba y el tronco de ese proyecto dejaba de
-- indexarse. Aquí se crea acotado y con el mismo nombre, antes en el orden: en una base nueva la 620300 (IF NOT EXISTS) ya lo
-- encuentra, y en una que ya tenía el ancho lo sustituye (el migrador admite fuera de orden). No se pierde ninguna fila: solo
-- quedan fuera del índice nombres que no pueden ser los de ninguna cuenta. Las consultas repiten la condición (topes_agente.sql).
-- +goose Up
SET lock_timeout = 0;
-- jighub:compatible: la versión anterior solo lo usa para leer; sin él su consulta sigue dando lo mismo.
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_agent_time;
CREATE INDEX CONCURRENTLY trunk_index_agent_time ON trunk_index (agent, landed_at DESC)
    WHERE kind = 'land' AND octet_length(agent) <= 1000;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_agent_time;
