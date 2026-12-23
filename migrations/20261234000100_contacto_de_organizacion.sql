-- +goose Up
-- El lugar y el correo de contacto que una organización publica en su página. Los pone un dueño.
CREATE TABLE org_contacts (
    org_id        uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    location      text NOT NULL DEFAULT '' CHECK (char_length(location) <= 100),
    contact_email text NOT NULL DEFAULT '' CHECK (char_length(contact_email) <= 254)
);
SELECT jighub_rls_aplicar('org_contacts', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_contacts;
