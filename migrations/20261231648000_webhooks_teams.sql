-- +goose Up
-- Webhooks con formato Microsoft Teams (flujo de Workflows).

-- jighub:compatible: solo amplía los valores admitidos; la versión anterior da por fallida la entrega de un formato que no conoce
ALTER TABLE webhooks DROP CONSTRAINT webhooks_format_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE webhooks ADD CONSTRAINT webhooks_format_check CHECK (format IN ('json', 'slack', 'discord', 'teams')) NOT VALID;
ALTER TABLE webhooks VALIDATE CONSTRAINT webhooks_format_check;

-- +goose Down
UPDATE webhooks SET format = 'json', active = false WHERE format = 'teams';
ALTER TABLE webhooks DROP CONSTRAINT webhooks_format_check;
ALTER TABLE webhooks ADD CONSTRAINT webhooks_format_check CHECK (format IN ('json', 'slack', 'discord')) NOT VALID;
ALTER TABLE webhooks VALIDATE CONSTRAINT webhooks_format_check;
