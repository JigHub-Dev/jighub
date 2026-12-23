-- +goose Up
-- Los enlaces de la página de una organización, además de su sitio (organizations.website). Los pone un dueño.
CREATE TABLE org_links (
    org_id   uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    position smallint NOT NULL CHECK (position BETWEEN 0 AND 4),
    label    text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 40),
    url      text NOT NULL CHECK (char_length(url) <= 300 AND url LIKE 'https://%'),
    PRIMARY KEY (org_id, position)
);
SELECT jighub_rls_aplicar('org_links', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_links;
