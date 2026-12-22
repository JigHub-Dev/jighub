-- +goose Up
-- Qué versión de las condiciones y de la privacidad aceptó cada persona, cuándo y por qué vía (internal/web/legal.go).
CREATE TABLE terms_acceptances (
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    version     text NOT NULL,
    via         text NOT NULL,
    ip          text NOT NULL DEFAULT '',
    accepted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, version)
);

-- Personas suspendidas por quien administra la instalación. `hidden` es lo que la suspensión cerró o escondió, para
-- devolverlo al levantarla (internal/accounts/suspension.go).
CREATE TABLE account_suspensions (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    suspended_by uuid REFERENCES users (id) ON DELETE SET NULL,
    reason       text NOT NULL,
    hidden       jsonb NOT NULL,
    suspended_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE account_suspensions;
DROP TABLE terms_acceptances;
