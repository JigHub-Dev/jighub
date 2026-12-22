-- +goose Up
-- Propuestas: borrador (no se une ni avisa a quienes aprueban hasta marcarla lista) y la aprobación de zona pendiente.
--
-- `draft` es parte de una propuesta abierta: el estado visible «Borrador» sale de state = 'open' AND draft.
-- `pending_approval` es el id de la aprobación de jig (A3…) que retiene el land de «Unir»; mientras exista, la propuesta
-- no se une otra vez ni se cierra, y el Watcher la resuelve cuando jig decide (unida con su @N, o de vuelta a abierta).
-- `pending_by_*` es quien pulsó «Unir»: consta como `merged_by` cuando el cambio entra.
ALTER TABLE proposals
    ADD COLUMN draft            boolean NOT NULL DEFAULT false,
    ADD COLUMN pending_approval text,
    ADD COLUMN pending_by_id    uuid,
    ADD COLUMN pending_by_name  text,
    ADD COLUMN pending_at       timestamptz;
CREATE INDEX proposals_pending_idx ON proposals (project_id) WHERE pending_approval IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS proposals_pending_idx;
ALTER TABLE proposals DROP COLUMN IF EXISTS pending_at, DROP COLUMN IF EXISTS pending_by_name, DROP COLUMN IF EXISTS pending_by_id,
    DROP COLUMN IF EXISTS pending_approval, DROP COLUMN IF EXISTS draft;
