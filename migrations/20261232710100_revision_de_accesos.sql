-- +goose Up
-- Revisión periódica de accesos: si a los dueños de una organización se les recuerda y cuándo fue la última vez. Sin fila,
-- se les recuerda. Y el permiso org.access.review en el programa de terminal.
CREATE TABLE org_access_reviews (
    org_id      uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    remind      boolean NOT NULL DEFAULT true,
    reminded_at timestamptz,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_access_reviews', NULL, NULL, 'estricta');

UPDATE oauth_apps SET scopes = scopes || ARRAY['org.access.review']
WHERE client_id = 'jighub-terminal' AND NOT 'org.access.review' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = array_remove(scopes, 'org.access.review') WHERE client_id = 'jighub-terminal';
SELECT jighub_rls_quitar('org_access_reviews');
DROP TABLE org_access_reviews;
