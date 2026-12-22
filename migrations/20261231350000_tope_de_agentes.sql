-- +goose Up
-- El tope de agentes que la administración le pone a una persona concreta, por encima del de la instalación.
CREATE TABLE agent_grants (
    user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    max_agents integer NOT NULL CHECK (max_agents > 0),
    set_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE agent_grants;
