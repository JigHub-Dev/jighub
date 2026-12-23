-- Trabajo que se repite (docs/diseno/issues-repetidos.md): varios días de la semana y cada dos semanas. `weekdays` ocupa el
-- sitio de `weekday`, que ya no lee nadie.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE recurring_issues
    ADD COLUMN weekdays    smallint[] NOT NULL DEFAULT '{}' CHECK (weekdays <@ ARRAY[0, 1, 2, 3, 4, 5, 6]::smallint[]),
    ADD COLUMN every_weeks smallint NOT NULL DEFAULT 1 CHECK (every_weeks IN (1, 2));
SELECT set_config('jighub.bypass', 'on', true);
UPDATE recurring_issues SET weekdays = ARRAY[weekday] WHERE every = 'week';
SELECT set_config('jighub.bypass', 'off', true);

-- +goose Down
ALTER TABLE recurring_issues DROP COLUMN weekdays, DROP COLUMN every_weeks;
