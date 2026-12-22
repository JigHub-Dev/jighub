-- +goose Up
-- Topes de avisos entre personas (internal/conv/avisos.go): a cuántas avisó cada cuenta en las últimas 24 horas.
CREATE TABLE notice_sends (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    stranger   boolean NOT NULL,
    mailed     boolean NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX notice_sends_account ON notice_sends (account, created_at);
CREATE INDEX notice_sends_recipient ON notice_sends (recipient);

-- Un aviso entre quienes no trabajan juntos sale por correo sin el extracto del texto.
ALTER TABLE conv_notices ADD COLUMN stranger boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE conv_notices DROP COLUMN stranger;
DROP TABLE notice_sends;
