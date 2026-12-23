-- +goose Up
-- El texto que una organización enseña en su página solo a sus miembros. Va aparte de `organizations`, que no lleva RLS.
CREATE TABLE org_member_readmes (
    org_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    readme text NOT NULL CHECK (char_length(readme) BETWEEN 1 AND 10000)
);

SELECT jighub_rls_aplicar('org_member_readmes', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_member_readmes;
