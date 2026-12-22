-- +goose Up
-- Quien fue sumado a una organización por su nombre de usuario, sin aceptarlo (en la nube), y quien salió por su cuenta de una
-- organización que lo sincroniza por SCIM (docs/CUENTAS-Y-PERMISOS.md, «Sumar a alguien por su nombre»).
ALTER TABLE org_members ADD COLUMN unaccepted boolean NOT NULL DEFAULT false;
ALTER TABLE scim_resources ADD COLUMN left_by_self boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_members DROP COLUMN unaccepted;
ALTER TABLE scim_resources DROP COLUMN left_by_self;
