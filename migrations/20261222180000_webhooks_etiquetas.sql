-- +goose Up
-- Filtro opcional por etiqueta en los webhooks: vacío recibe todo; con nombres, solo los eventos de cambios, issues o
-- propuestas que lleven alguna de esas etiquetas del proyecto (sin distinguir mayúsculas). Se guardan los nombres como
-- los escribió la persona.

ALTER TABLE webhooks ADD COLUMN labels text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE webhooks DROP COLUMN labels;
