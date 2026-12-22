-- +goose Up
-- La baja por SCIM se recuerda también por la huella del correo: borrar la cuenta borra sus scim_resources (baja.sql) y con
-- ellos se perdía la marca. Solo huellas: de una cuenta borrada no se guarda el correo. Reactivarla la levanta (lifted_at).
CREATE TABLE scim_bajas (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email_hash bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    lifted_at  timestamptz,
    PRIMARY KEY (org_id, email_hash)
);
SELECT jighub_rls_aplicar('scim_bajas', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE scim_bajas;
