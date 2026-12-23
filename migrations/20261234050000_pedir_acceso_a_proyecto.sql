-- +goose Up
-- Pedir acceso a un proyecto (internal/accounts/accesos_peticiones.go). Una tabla nueva: la versión anterior no la conoce. Las
-- resueltas se quedan para el tope diario. org_id lo copia del proyecto el disparador.
CREATE TABLE project_access_requests (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid        NOT NULL,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text        NOT NULL CHECK (role IN ('reader', 'contributor', 'maintainer')),
    note       text        NOT NULL DEFAULT '',
    status     text        NOT NULL DEFAULT 'pendiente' CHECK (status IN ('pendiente', 'aceptada', 'rechazada', 'anulada', 'vencida')),
    decided_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz
);
CREATE UNIQUE INDEX project_access_requests_pending_key ON project_access_requests (project_id, user_id) WHERE status = 'pendiente';
CREATE INDEX project_access_requests_user_idx ON project_access_requests (org_id, user_id, created_at);
SELECT jighub_rls_aplicar('project_access_requests', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE project_access_requests;
DROP FUNCTION IF EXISTS jighub_org_de_project_access_requests();
