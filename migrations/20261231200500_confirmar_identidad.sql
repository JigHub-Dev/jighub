-- +goose Up
-- «Confirma que eres tú» antes de cambios sensibles (docs/CUENTAS-Y-PERMISOS.md): la sesión recuerda cuándo y con qué
-- se confirmó por última vez. Vale 10 minutos y solo para esa sesión.
ALTER TABLE sessions
    ADD COLUMN confirmed_at     timestamptz,
    ADD COLUMN confirmed_method text NOT NULL DEFAULT '';
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check
    CHECK (kind IN ('registro', 'entrada', 'recuperacion', 'oauth', 'agregar-passkey', 'registro-invitado', 'confirmar'));

-- +goose Down
DELETE FROM auth_ceremonies WHERE kind = 'confirmar';
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check
    CHECK (kind IN ('registro', 'entrada', 'recuperacion', 'oauth', 'agregar-passkey', 'registro-invitado'));
ALTER TABLE sessions DROP COLUMN confirmed_method, DROP COLUMN confirmed_at;
