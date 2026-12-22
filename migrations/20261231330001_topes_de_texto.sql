-- +goose Up
-- Topes de lo que se escribe en la conversación (internal/accounts/escritura.go): lo escrito en las últimas 24 horas por cada
-- cuenta y lo que suma cada proyecto.
CREATE TABLE text_writes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account    uuid NOT NULL,
    kind       text NOT NULL,
    bytes      integer NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX text_writes_account ON text_writes (account, created_at);

CREATE TABLE project_text (
    project_id    uuid PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    bytes         bigint NOT NULL,
    outside_bytes bigint NOT NULL
);

-- +goose Down
DROP TABLE project_text;
DROP TABLE text_writes;
