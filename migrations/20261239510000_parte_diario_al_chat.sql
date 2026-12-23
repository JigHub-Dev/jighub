-- +goose Up
-- jighub:compatible: columnas nuevas, nulas o con valor por defecto; la versión anterior no las nombra.
-- El parte diario del enjambre en el chat de un webhook de proyecto. Apagado mientras daily_hour sea nulo. daily_by es quien lo
-- encendió (con sus permisos se arma); daily_day, el día ya atendido en su zona, y daily_at, hasta dónde se contó.
ALTER TABLE webhooks
    ADD COLUMN daily_hour smallint CHECK (daily_hour BETWEEN 0 AND 23),
    ADD COLUMN daily_zone text NOT NULL DEFAULT '' CHECK (char_length(daily_zone) <= 64),
    ADD COLUMN daily_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN daily_day  text NOT NULL DEFAULT '',
    ADD COLUMN daily_at   timestamptz;

-- +goose Down
ALTER TABLE webhooks DROP COLUMN daily_at, DROP COLUMN daily_day, DROP COLUMN daily_by, DROP COLUMN daily_zone, DROP COLUMN daily_hour;
