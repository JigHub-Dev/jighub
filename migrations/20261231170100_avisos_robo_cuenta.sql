-- +goose Up
-- Cambio de la dirección de correo de avisos pendiente de confirmar desde la dirección nueva: una fila por cuenta. Del enlace
-- solo se guarda su SHA-256, y lo genera el trabajo que envía el correo (nunca está en claro en la base).
CREATE TABLE email_confirmations (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    email        text NOT NULL,
    token_hash   bytea,
    created_at   timestamptz NOT NULL DEFAULT now(),
    sent_at      timestamptz,
    expires_at   timestamptz NOT NULL,
    done_at      timestamptz,
    -- Tope de peticiones por hora, para que nadie use esto para llenar buzones ajenos.
    window_start timestamptz NOT NULL DEFAULT now(),
    requests     integer NOT NULL DEFAULT 1
);

-- Correos de seguridad a una dirección concreta (la anterior ya no es la de la cuenta cuando sale el correo). Sin secretos.
CREATE TABLE security_mails (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    address    text NOT NULL,
    subject    text NOT NULL,
    body       text NOT NULL,
    href       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at    timestamptz
);
CREATE INDEX security_mails_pendientes ON security_mails (id) WHERE sent_at IS NULL;

-- +goose Down
DROP TABLE security_mails;
DROP TABLE email_confirmations;
