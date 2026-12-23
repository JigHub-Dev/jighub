-- +goose Up
-- jighub:compatible: una columna nueva vacía; vacía, cada miembro sigue con su rol de la organización.
-- Permiso base (internal/web/ayuda/reglas.md): hasta dónde llega en los proyectos internos y públicos el rol que da ser miembro.
ALTER TABLE org_member_privileges ADD COLUMN base_role text NOT NULL DEFAULT '' CHECK (base_role IN ('', 'reader', 'contributor'));

-- +goose Down
ALTER TABLE org_member_privileges DROP COLUMN base_role;
