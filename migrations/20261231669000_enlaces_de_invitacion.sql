-- +goose Up
-- El enlace de invitación también puede ser a un proyecto (project_id), y crear la cuenta con él lo deja tomado por esa cuenta
-- (claimed_by) sin darle todavía nada: lo que da se acepta a mano. crea_cuentas: quien lo creó administraba la instalación
-- en ese momento, así que da de alta como la administración; un ascenso posterior no cambia lo que se le dijo al crearlo.
-- docs/diseno/enlace-de-invitacion.md.
ALTER TABLE org_invitations
    ADD COLUMN project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    ADD COLUMN claimed_by uuid REFERENCES users (id) ON DELETE CASCADE,
    ADD COLUMN crea_cuentas boolean NOT NULL DEFAULT false;
-- jighub:compatible: la tabla solo crece con lo que invita una persona y está casi vacía; el índice se crea en un instante
CREATE INDEX org_invitations_project_idx ON org_invitations (project_id) WHERE project_id IS NOT NULL;

-- +goose Down
DROP INDEX org_invitations_project_idx;
ALTER TABLE org_invitations DROP COLUMN crea_cuentas, DROP COLUMN claimed_by, DROP COLUMN project_id;
