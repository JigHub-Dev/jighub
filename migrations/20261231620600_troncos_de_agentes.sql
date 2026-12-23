-- Troncos de un agente (docs en /ayuda/agentes, internal/tokens/troncos.go): en qué troncos puede entrar cambios. Una fila por
-- agente; sin fila, en todos. Es de la cuenta y no de una organización, como agent_hours: sin org_id ni política.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe (y no limita a nadie).
-- +goose Up
CREATE TABLE agent_trunks (
    agent_id   uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    trunks     text[] NOT NULL CHECK (cardinality(trunks) BETWEEN 1 AND 20),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE agent_trunks;
