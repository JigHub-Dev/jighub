-- +goose Up
-- Más reglas de despliegue y aprobación (docs/diseno/despliegues.md): varios vistos buenos, caducidad de lo que nadie decide,
-- recordatorio a quien tiene que decidir, uno a la vez por entorno y el historial de decisiones. Todo se añade.
ALTER TABLE environments
    ADD COLUMN approvals_required integer NOT NULL DEFAULT 1 CHECK (approvals_required BETWEEN 1 AND 6),
    -- Horas que un pedido puede esperar el visto bueno antes de cancelarse solo; 0: nunca.
    ADD COLUMN expire_hours       integer NOT NULL DEFAULT 0 CHECK (expire_hours BETWEEN 0 AND 2160),
    -- Uno en curso a la vez, y un pedido nuevo sustituye al que todavía esperaba.
    ADD COLUMN one_at_a_time      boolean NOT NULL DEFAULT false;

ALTER TABLE deployments
    ADD COLUMN approved_by_ids uuid[] NOT NULL DEFAULT '{}',
    ADD COLUMN reminded_at     timestamptz;
CREATE INDEX deployments_requested_idx ON deployments (created_at, id) WHERE state = 'pedido';

-- kind dice qué decisión fue un evento (approve, reject, skip, expire, supersede); vacío en los demás.
ALTER TABLE deployment_events ADD COLUMN kind text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE deployment_events DROP COLUMN kind;
DROP INDEX deployments_requested_idx;
ALTER TABLE deployments DROP COLUMN reminded_at, DROP COLUMN approved_by_ids;
ALTER TABLE environments DROP COLUMN one_at_a_time, DROP COLUMN expire_hours, DROP COLUMN approvals_required;
