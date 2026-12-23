-- +goose Up
-- Espera programada, ventana horaria y congelación antes de desplegar (docs/diseno/despliegues.md). Todo se añade con un valor
-- que no cambia nada de lo que ya había.
ALTER TABLE environments
    ADD COLUMN wait_minutes    integer NOT NULL DEFAULT 0 CHECK (wait_minutes BETWEEN 0 AND 43200),
    -- El bit de cada día de la semana (el 0 es domingo); 0: sin ventana. Desde y hasta son minutos desde las 00:00 en esa zona.
    ADD COLUMN window_days     integer NOT NULL DEFAULT 0 CHECK (window_days BETWEEN 0 AND 127),
    ADD COLUMN window_from     integer NOT NULL DEFAULT 0 CHECK (window_from BETWEEN 0 AND 1439),
    ADD COLUMN window_to       integer NOT NULL DEFAULT 0 CHECK (window_to BETWEEN 0 AND 1439),
    ADD COLUMN window_zone     text NOT NULL DEFAULT '' CHECK (char_length(window_zone) <= 64),
    ADD COLUMN respects_freeze boolean NOT NULL DEFAULT false;

-- not_before: no puede empezar antes. held: está autorizado y todavía esperando; al soltarse se avisa una vez. skipped_*: la
-- persona que saltó la espera.
ALTER TABLE deployments
    ADD COLUMN not_before timestamptz,
    ADD COLUMN held       boolean NOT NULL DEFAULT false,
    ADD COLUMN skipped_by text NOT NULL DEFAULT '',
    ADD COLUMN skipped_at timestamptz;
CREATE INDEX deployments_held_idx ON deployments (created_at, id) WHERE held;

-- +goose Down
DROP INDEX deployments_held_idx;
ALTER TABLE deployments DROP COLUMN skipped_at, DROP COLUMN skipped_by, DROP COLUMN held, DROP COLUMN not_before;
ALTER TABLE environments DROP COLUMN respects_freeze, DROP COLUMN window_zone, DROP COLUMN window_to, DROP COLUMN window_from, DROP COLUMN window_days, DROP COLUMN wait_minutes;
