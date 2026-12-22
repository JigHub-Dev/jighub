-- +goose Up
-- Enlaces de recuperación de un solo uso (los emite `jighub admin enlace`): entran como una ceremonia más, con vencimiento.
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check CHECK (kind IN ('registro', 'entrada', 'recuperacion'));

-- +goose Down
DELETE FROM auth_ceremonies WHERE kind = 'recuperacion';
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check CHECK (kind IN ('registro', 'entrada'));
