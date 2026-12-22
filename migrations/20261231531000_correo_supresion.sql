-- +goose Up
-- Direcciones que el servidor de correo rechaza para siempre: solo se les escriben los códigos de acceso.
CREATE TABLE mail_suppressed (
    address text PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mail_suppressed;
