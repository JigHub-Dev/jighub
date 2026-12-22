-- +goose Up
-- Freno del código de la app con tope por día (internal/twofactor): `day_failures` son los fallos desde `day_started_at`
-- (ventana de 24 h; un acierto no los borra) y `alerted_at` es el último bloqueo del que se avisó (uno al día).
ALTER TABLE user_totp
    ADD COLUMN day_failures   integer NOT NULL DEFAULT 0,
    ADD COLUMN day_started_at timestamptz,
    ADD COLUMN alerted_at     timestamptz;

-- +goose Down
ALTER TABLE user_totp
    DROP COLUMN alerted_at,
    DROP COLUMN day_started_at,
    DROP COLUMN day_failures;
