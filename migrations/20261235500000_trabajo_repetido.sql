-- Trabajo que el enjambre repite solo (docs/diseno/issues-repetidos.md): una repetición puede meter su issue en la cola de
-- agentes, o crear un plan entero (issue padre y tareas). `max_open` es cuántas ejecuciones abiertas se toleran cuando no se
-- salta la fecha con la anterior abierta, y `open_numbers` los issues que creó y seguían abiertos la última vez.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE recurring_issues
    ADD COLUMN queue        boolean NOT NULL DEFAULT false,
    ADD COLUMN priority     smallint NOT NULL DEFAULT 0 CHECK (priority BETWEEN -1 AND 1),
    ADD COLUMN needs        text[] NOT NULL DEFAULT '{}',
    ADD COLUMN plan         jsonb CHECK (octet_length(plan::text) <= 524288),
    ADD COLUMN max_open     smallint NOT NULL DEFAULT 5 CHECK (max_open BETWEEN 2 AND 10),
    ADD COLUMN open_numbers integer[] NOT NULL DEFAULT '{}';
-- Cada día, además de cada semana o cada mes («cada noche, repasa las pruebas»).
-- jighub:compatible: la restricción solo admite además 'day'; lo que escribe el binario anterior sigue valiendo.
ALTER TABLE recurring_issues DROP CONSTRAINT recurring_issues_every_check,
    ADD CONSTRAINT recurring_issues_every_check CHECK (every IN ('day', 'week', 'month'));

-- +goose Down
DELETE FROM recurring_issues WHERE every = 'day';
ALTER TABLE recurring_issues DROP CONSTRAINT recurring_issues_every_check,
    ADD CONSTRAINT recurring_issues_every_check CHECK (every IN ('week', 'month'));
ALTER TABLE recurring_issues DROP COLUMN queue, DROP COLUMN priority, DROP COLUMN needs, DROP COLUMN plan,
    DROP COLUMN max_open, DROP COLUMN open_numbers;
