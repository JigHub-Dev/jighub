-- +goose Up
-- jighub:compatible: una columna nueva apagada; apagada, invita quien ya podía.
-- Privilegios de los miembros (internal/web/ayuda/reglas.md): dar acceso a gente de fuera solo los dueños.
ALTER TABLE org_member_privileges ADD COLUMN owners_invite_outside boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_member_privileges DROP COLUMN owners_invite_outside;
