-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee.
-- Organizaciones que solo borran proyectos con margen (internal/onboarding/margen_de_borrado.go). Una fila: encendido.
CREATE TABLE org_deletion_grace (
    org_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    since  timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_deletion_grace', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_deletion_grace;
