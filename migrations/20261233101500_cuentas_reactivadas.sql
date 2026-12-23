-- +goose Up
-- Cuándo se reactivó por última vez una cuenta: la desactivación de cuentas inactivas cuenta desde ahí, o quien acaba de
-- reactivarse volvería a caer en la siguiente vuelta (internal/cuentas).
ALTER TABLE users ADD COLUMN reactivated_at timestamptz;

-- +goose StatementBegin
CREATE FUNCTION jighub_cuenta_reactivada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.reactivated_at = now();
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo escribe la columna nueva, que la versión anterior no lee
CREATE TRIGGER users_cuenta_reactivada BEFORE UPDATE OF disabled_at ON users
    FOR EACH ROW WHEN (OLD.disabled_at IS NOT NULL AND NEW.disabled_at IS NULL)
    EXECUTE FUNCTION jighub_cuenta_reactivada();

-- +goose Down
DROP TRIGGER users_cuenta_reactivada ON users;
DROP FUNCTION jighub_cuenta_reactivada();
ALTER TABLE users DROP COLUMN reactivated_at;
