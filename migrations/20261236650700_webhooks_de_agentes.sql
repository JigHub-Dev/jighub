-- Qué agentes crearon o redirigieron un webhook de organización: solo entrega lo que todos ellos pueden ver hoy
-- (internal/webhooks/agentes.go). Columna con valor por omisión: la versión anterior no la usa.
-- +goose Up
ALTER TABLE webhooks ADD COLUMN agent_authors uuid[] NOT NULL DEFAULT '{}';

SELECT set_config('jighub.bypass', 'on', true);
-- jighub:compatible: rellena la columna nueva; la versión anterior no la lee.
UPDATE webhooks w SET agent_authors = ARRAY[w.created_by]
FROM users u WHERE u.id = w.created_by AND u.kind = 'agent' AND w.project_id IS NULL;

-- +goose Down
ALTER TABLE webhooks DROP COLUMN agent_authors;
