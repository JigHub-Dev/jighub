-- Al rotar el secreto de un webhook, las entregas de las 24 horas siguientes van firmadas también con el anterior, para que
-- quien las recibe cambie el suyo sin perder ninguna. Columnas con valor por omisión: la versión anterior no las usa.
-- +goose Up
ALTER TABLE webhooks
    ADD COLUMN previous_secret_sealed bytea NOT NULL DEFAULT ''::bytea,
    ADD COLUMN previous_secret_until timestamptz;

-- +goose Down
ALTER TABLE webhooks
    DROP COLUMN previous_secret_sealed,
    DROP COLUMN previous_secret_until;
