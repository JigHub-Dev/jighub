-- +goose Up
-- Topes de las propuestas (internal/proposals/topes.go): si quien subió cada versión no podía entrar cambios, y las peticiones
-- recientes de cada cuenta (también las rechazadas).
ALTER TABLE proposal_revisions ADD COLUMN outside boolean NOT NULL DEFAULT false;

CREATE TABLE proposal_attempts (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account    uuid NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX proposal_attempts_account ON proposal_attempts (account, created_at);

-- +goose Down
DROP TABLE proposal_attempts;
ALTER TABLE proposal_revisions DROP COLUMN outside;
