-- +goose Up
-- Importar y espejar por ssh (docs/PROYECTOS.md). jighub genera un par Ed25519 por proyecto: mientras se importa vive en la fila de la
-- importación y al registrar el proyecto pasa a `project_deploy_keys`. La privada va cifrada con la misma caja que los tokens.

-- `awaiting_key`: la importación espera a que alguien pegue la clave pública en el servidor de git. Reserva nombre y plaza como las
-- que ya están en marcha.
ALTER TABLE project_imports
    ADD COLUMN ssh_public_key text NOT NULL DEFAULT '',
    ADD COLUMN ssh_key_sealed bytea;
ALTER TABLE project_imports DROP CONSTRAINT project_imports_state_check;
ALTER TABLE project_imports ADD CONSTRAINT project_imports_state_check
    CHECK (state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering', 'done', 'failed', 'canceled'));
DROP INDEX project_imports_slug_active;
CREATE UNIQUE INDEX project_imports_slug_active ON project_imports (org_id, slug)
    WHERE state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering');
DROP INDEX project_imports_jigd_active;
CREATE UNIQUE INDEX project_imports_jigd_active ON project_imports (jigd_project)
    WHERE state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering');

CREATE TABLE project_deploy_keys (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    public_key text NOT NULL,
    key_sealed bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_deploy_keys', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE project_deploy_keys;
UPDATE project_imports SET state = 'canceled' WHERE state = 'awaiting_key';
DROP INDEX project_imports_slug_active;
CREATE UNIQUE INDEX project_imports_slug_active ON project_imports (org_id, slug)
    WHERE state IN ('queued', 'cloning', 'importing', 'registering');
DROP INDEX project_imports_jigd_active;
CREATE UNIQUE INDEX project_imports_jigd_active ON project_imports (jigd_project)
    WHERE state IN ('queued', 'cloning', 'importing', 'registering');
ALTER TABLE project_imports DROP CONSTRAINT project_imports_state_check;
ALTER TABLE project_imports ADD CONSTRAINT project_imports_state_check
    CHECK (state IN ('queued', 'cloning', 'importing', 'registering', 'done', 'failed', 'canceled'));
ALTER TABLE project_imports DROP COLUMN ssh_public_key, DROP COLUMN ssh_key_sealed;
