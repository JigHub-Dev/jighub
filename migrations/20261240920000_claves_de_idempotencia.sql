-- +goose Up
-- Las `Idempotency-Key` de la API (internal/idempotencia): en la base para que un reinicio no las olvide y para que valgan con
-- más de un proceso. La fila se abre antes de atender el envío (`status` nulo: en curso) y guarda después lo contestado, cifrado
-- con la clave de la instalación porque puede llevar secretos (el de un webhook recién creado).
-- Tabla global, como `dpop_proofs`: un envío puede no ser de ninguna organización (crear una) y a una fila solo se llega por su
-- `id`, que lleva dentro el token o la cuenta, la ruta y la clave.
CREATE TABLE api_idempotency_keys (
    id              text PRIMARY KEY,
    kind            text NOT NULL CHECK (kind IN ('post', 'commit')),
    account         uuid NOT NULL,
    claim           uuid NOT NULL,
    query_hash      bytea NOT NULL,
    body_hash       bytea,
    status          integer,
    response_sealed bytea,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
CREATE INDEX api_idempotency_keys_account ON api_idempotency_keys (account, kind, created_at);
CREATE INDEX api_idempotency_keys_expires ON api_idempotency_keys (expires_at);

-- +goose Down
DROP TABLE api_idempotency_keys;
