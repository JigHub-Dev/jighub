-- +goose Up
-- Quién entró en una organización por un alta de la administración de la instalación: al recortar el token hacia jig, eso no es
-- «la sumaron» (ProjectsOfOwn, internal/tokens/exchange.go). Lo anterior a esta columna queda en falso.
-- jighub:compatible: la versión anterior no nombra la columna al insertar y toma el valor por omisión
ALTER TABLE org_members ADD COLUMN added_by_admin boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_members DROP COLUMN added_by_admin;
