-- +goose Up
-- Verificación en dos pasos: TOTP con códigos de recuperación, retos de segundo factor al entrar y la política
-- «exigir 2FA o passkey» por organización.

-- El secreto TOTP va cifrado con la clave maestra de la instalación (internal/secretbox); `aad` es el id de la cuenta.
-- `confirmed_at` nulo es un alta sin terminar: todavía no cuenta como segundo factor. `last_step` es el último paso de
-- 30 s aceptado (un código no se acepta dos veces). Los intentos fallidos bloquean la cuenta un rato (`locked_until`).
CREATE TABLE user_totp (
    user_id         uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret_sealed   bytea NOT NULL,
    confirmed_at    timestamptz,
    last_step       bigint NOT NULL DEFAULT 0,
    failed_attempts integer NOT NULL DEFAULT 0,
    locked_until    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- Códigos de recuperación de un solo uso: solo se guarda su SHA-256.
CREATE TABLE recovery_codes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  bytea NOT NULL UNIQUE,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recovery_codes_user_idx ON recovery_codes (user_id);

-- Entrar con GitHub, Google o el enlace de recuperación a una cuenta con TOTP no abre sesión: deja un reto. Solo quien
-- tiene la cookie del reto puede presentar el segundo factor; el reto no sirve para nada más y vence a los 5 minutos.
CREATE TABLE second_factor_challenges (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    via        text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX second_factor_challenges_expires_idx ON second_factor_challenges (expires_at);

-- Política por organización: quien no tenga una passkey o un TOTP no abre sus proyectos. Apagada por defecto.
ALTER TABLE organizations ADD COLUMN require_strong_auth boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE organizations DROP COLUMN require_strong_auth;
DROP TABLE second_factor_challenges;
DROP TABLE recovery_codes;
DROP TABLE user_totp;
