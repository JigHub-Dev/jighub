-- +goose Up
-- Direcciones con fallos pasajeros seguidos: cuándo toca el siguiente intento. Se borra al salir un correo.
CREATE TABLE mail_retries (
    address    text PRIMARY KEY,
    attempts   integer NOT NULL,
    next_try   timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mail_retries;
