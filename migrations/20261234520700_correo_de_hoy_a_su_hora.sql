-- El correo de «Hoy» sale a la hora que pide cada persona, en su zona horaria, y de los proyectos que elija
-- (docs/diseno/RESUMEN-DEL-DIA.md). summary_projects vacío son todos los suyos. summary_period es el último día (AAAA-MM-DD)
-- o semana (AAAA-Wss), en su zona, para el que ya se preparó: así sale una vez aunque la pasada se repita.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE notification_prefs
    ADD COLUMN summary_hour     smallint NOT NULL DEFAULT 12 CHECK (summary_hour BETWEEN 0 AND 23),
    ADD COLUMN summary_timezone text     NOT NULL DEFAULT 'UTC' CHECK (char_length(summary_timezone) BETWEEN 1 AND 64),
    ADD COLUMN summary_projects uuid[]   NOT NULL DEFAULT '{}' CHECK (cardinality(summary_projects) <= 100),
    ADD COLUMN summary_period   text     NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE notification_prefs
    DROP COLUMN summary_hour, DROP COLUMN summary_timezone, DROP COLUMN summary_projects, DROP COLUMN summary_period;
