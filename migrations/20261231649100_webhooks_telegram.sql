-- +goose Up
-- Webhooks con formato Telegram (docs/diseno/WEBHOOKS-TELEGRAM.md): el chat, y el token del bot cifrado con la clave maestra.
ALTER TABLE webhooks ADD COLUMN telegram_chat text NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN token_sealed bytea;
-- jighub:compatible: solo amplía los valores admitidos; la versión anterior da por fallida la entrega de un formato que no conoce
ALTER TABLE webhooks DROP CONSTRAINT webhooks_format_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE webhooks ADD CONSTRAINT webhooks_format_check CHECK (format IN ('json', 'slack', 'discord', 'teams', 'telegram')) NOT VALID;
ALTER TABLE webhooks VALIDATE CONSTRAINT webhooks_format_check;

-- +goose Down
UPDATE webhooks SET format = 'json', active = false WHERE format = 'telegram';
ALTER TABLE webhooks DROP CONSTRAINT webhooks_format_check;
ALTER TABLE webhooks ADD CONSTRAINT webhooks_format_check CHECK (format IN ('json', 'slack', 'discord', 'teams')) NOT VALID;
ALTER TABLE webhooks VALIDATE CONSTRAINT webhooks_format_check;
ALTER TABLE webhooks DROP COLUMN token_sealed;
ALTER TABLE webhooks DROP COLUMN telegram_chat;
