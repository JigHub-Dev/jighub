-- +goose Up
-- jighub:compatible: tabla nueva y vacía que solo lee y escribe esta versión.
-- Traspaso con aceptación (docs/diseno/traspaso-de-proyecto.md): la petición a una persona u organización que quien la manda
-- no administra. No da acceso a nada. Las contestadas se guardan para los frenos; si el proyecto se borra, se quedan sin él
-- para que borrar no devuelva cupo.
CREATE TABLE project_transfer_requests (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE, -- la dueña de ahora
    project_id   uuid        REFERENCES projects (id) ON DELETE SET NULL,
    dest_org_id  uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    requested_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    closed_at    timestamptz,
    outcome      text CHECK (outcome IN ('accepted', 'rejected', 'cancelled', 'expired')),
    CHECK ((closed_at IS NULL) = (outcome IS NULL))
);
CREATE UNIQUE INDEX project_transfer_requests_pendiente_idx ON project_transfer_requests (project_id) WHERE outcome IS NULL;
CREATE INDEX project_transfer_requests_project_idx ON project_transfer_requests (project_id);
CREATE INDEX project_transfer_requests_org_idx ON project_transfer_requests (org_id);
CREATE INDEX project_transfer_requests_dest_idx ON project_transfer_requests (dest_org_id);
CREATE INDEX project_transfer_requests_quien_idx ON project_transfer_requests (requested_by, created_at);
SELECT jighub_rls_aplicar('project_transfer_requests', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_transfer_requests');
DROP TABLE project_transfer_requests;
