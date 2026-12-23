-- +goose Up
-- Con qué acceso estaba quien otra persona sacó de la organización, para poder devolvérselo durante 90 días
-- (internal/accounts/reincorporar.go). Se escribe al quitarla y se borra al devolverla, al volver a sumarla o al borrar la
-- cuenta. restore_by: en la nube vuelve por invitación y el acceso se repone cuando la acepta.
CREATE TABLE org_former_members (
    org_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('reader', 'contributor', 'maintainer', 'owner')),
    teams jsonb NOT NULL DEFAULT '[]',
    projects jsonb NOT NULL DEFAULT '[]',
    removed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    removed_at timestamptz NOT NULL DEFAULT now(),
    restore_by uuid REFERENCES users (id) ON DELETE SET NULL,
    PRIMARY KEY (org_id, user_id)
);
CREATE INDEX org_former_members_user_idx ON org_former_members (user_id);

SELECT jighub_rls_aplicar('org_former_members', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_former_members;
