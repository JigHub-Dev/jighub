-- +goose Up
-- jighub:compatible: una tabla nueva vacía; sin filas todo sigue como estaba.
-- Privilegios de los miembros de una organización (internal/web/ayuda/reglas.md): lo que sus dueños quitan a quien
-- no lo es. Cada columna apagada o vacía deja las cosas como sin fila.
CREATE TABLE org_member_privileges (
    org_id                 uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    owners_create_projects boolean NOT NULL DEFAULT false,
    owners_create_teams    boolean NOT NULL DEFAULT false,
    max_visibility         text NOT NULL DEFAULT '' CHECK (max_visibility IN ('', 'internal', 'private')),
    updated_by             uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at             timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_member_privileges', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('org_member_privileges');
DROP TABLE org_member_privileges;
