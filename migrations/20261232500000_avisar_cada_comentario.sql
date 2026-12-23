-- +goose Up
-- Quien sigue un issue puede pedir además cada comentario nuevo. Por omisión no: los avisos siguen siendo por excepción.
ALTER TABLE conv_subscriptions ADD COLUMN every_comment boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE conv_subscriptions DROP COLUMN every_comment;
