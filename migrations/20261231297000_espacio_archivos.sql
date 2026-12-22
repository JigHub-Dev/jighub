-- +goose Up
-- Todo archivo que jighub guarda cuenta en el tope de su dueño (SumStoredFileBytes).

-- Quién paga el contenido de cada versión de una propuesta: quien la sube, o su responsable si es un agente. Las versiones
-- anteriores a estas columnas (las dos vacías) las paga el responsable de la propuesta.
ALTER TABLE proposal_revisions ADD COLUMN charged_user uuid, ADD COLUMN charged_org uuid;
CREATE INDEX proposal_revisions_charged_user_idx ON proposal_revisions (charged_user) WHERE charged_user IS NOT NULL;
CREATE INDEX proposal_revisions_charged_org_idx ON proposal_revisions (charged_org) WHERE charged_org IS NOT NULL;

-- Lo que ocupa en el disco de jighub el clon git de un espejo.
ALTER TABLE project_mirrors ADD COLUMN clone_bytes bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE project_mirrors DROP COLUMN clone_bytes;
DROP INDEX proposal_revisions_charged_org_idx;
DROP INDEX proposal_revisions_charged_user_idx;
ALTER TABLE proposal_revisions DROP COLUMN charged_org, DROP COLUMN charged_user;
