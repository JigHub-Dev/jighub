-- +goose Up
-- Plantilla del cuerpo de un webhook con formato json (docs/diseno/WEBHOOKS-PLANTILLA.md). Vacía: se envía el evento completo.
-- Que solo valga con el formato json lo comprueba el servicio.
ALTER TABLE webhooks ADD COLUMN body_template text NOT NULL DEFAULT '' CHECK (octet_length(body_template) <= 4096);

-- +goose Down
ALTER TABLE webhooks DROP COLUMN body_template;
