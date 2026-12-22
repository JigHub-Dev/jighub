-- +goose Up
-- Menciones de equipo con efecto de cada cuenta en la última hora (internal/conv/equipos.go).
CREATE TABLE team_mention_sends (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL
);
CREATE INDEX team_mention_sends_account ON team_mention_sends (account, created_at);

-- +goose Down
DROP TABLE team_mention_sends;
