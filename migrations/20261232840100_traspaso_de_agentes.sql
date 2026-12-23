-- +goose Up
-- Pasar la responsabilidad de un agente a otra persona: se le pide y lo acepta ella. Es de dos cuentas, sin organización.
-- jighub:compatible: tabla nueva que la versión anterior no lee ni escribe.
CREATE TABLE agent_transfers (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    from_user  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    to_user    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    outcome    text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'accepted', 'rejected', 'cancelled', 'expired')),
    closed_at  timestamptz
);
CREATE UNIQUE INDEX agent_transfers_pendiente_idx ON agent_transfers (agent_id) WHERE outcome = '';
CREATE INDEX agent_transfers_para_idx ON agent_transfers (to_user) WHERE outcome = '';
CREATE INDEX agent_transfers_de_idx ON agent_transfers (from_user, created_at);

-- +goose Down
DROP TABLE agent_transfers;
