-- +goose Up
-- Cargos de una organización: lo que un dueño delega en un miembro sin hacerlo dueño (seguridad: leer su estado, su
-- auditoría y quién puede qué; facturación: el plan). Se van con la pertenencia.
CREATE TABLE org_duties (
    org_id     uuid NOT NULL,
    user_id    uuid NOT NULL,
    duty       text NOT NULL CHECK (duty IN ('security', 'billing')),
    granted_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id, duty),
    FOREIGN KEY (org_id, user_id) REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);

SELECT jighub_rls_aplicar('org_duties', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_duties;
