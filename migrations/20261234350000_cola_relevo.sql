-- Relevo de un issue de la cola (docs/diseno/COLA-DE-AGENTES.md): quien se queda sin contexto o sin presupuesto lo suelta diciendo
-- qué hizo, qué falta y dónde iba. `relays` cuenta los relevos desde que una persona lo puso.
-- jighub:compatible: columnas nuevas con valor por omisión; la versión anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN relays smallint NOT NULL DEFAULT 0 CHECK (relays >= 0);
ALTER TABLE issue_queue_attempts ADD COLUMN relay boolean NOT NULL DEFAULT false;
ALTER TABLE issue_queue_attempts ADD COLUMN remaining text NOT NULL DEFAULT '' CHECK (char_length(remaining) <= 500);
ALTER TABLE issue_queue_attempts ADD COLUMN jig_where text NOT NULL DEFAULT '' CHECK (char_length(jig_where) <= 200);

-- +goose Down
ALTER TABLE issue_queue_attempts DROP COLUMN jig_where;
ALTER TABLE issue_queue_attempts DROP COLUMN remaining;
ALTER TABLE issue_queue_attempts DROP COLUMN relay;
ALTER TABLE issue_queue DROP COLUMN relays;
