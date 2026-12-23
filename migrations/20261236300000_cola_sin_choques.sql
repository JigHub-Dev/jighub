-- La cola no pone a dos agentes en el mismo sitio (docs/diseno/COLA-DE-AGENTES.md, «Sin choques»): qué hacer cuando solo queda
-- lo que choca, desde cuándo se está dejando para después cada issue (pasado un plazo deja de esperar) y, en el trabajo que se
-- repite solo, las carpetas, la talla y el nivel del issue suelto que entra en la cola.
-- jighub:compatible: columnas nuevas con valor por omisión o nulas; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue_settings ADD COLUMN clash_wait boolean NOT NULL DEFAULT false;
ALTER TABLE issue_queue ADD COLUMN clash_since timestamptz;
ALTER TABLE recurring_issues
    ADD COLUMN folders text[] NOT NULL DEFAULT '{}',
    ADD COLUMN size    smallint NOT NULL DEFAULT 0 CHECK (size BETWEEN 0 AND 3),
    ADD COLUMN level   smallint NOT NULL DEFAULT 0 CHECK (level BETWEEN 0 AND 3);

-- +goose Down
ALTER TABLE recurring_issues DROP COLUMN folders, DROP COLUMN size, DROP COLUMN level;
ALTER TABLE issue_queue DROP COLUMN clash_since;
ALTER TABLE issue_queue_settings DROP COLUMN clash_wait;
