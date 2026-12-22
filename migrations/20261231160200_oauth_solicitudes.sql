-- +goose Up
-- Solicitudes de una persona para que un dueño apruebe una aplicación de terceros en su organización.
CREATE TABLE oauth_org_requests (
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_id       uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    requested_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, app_id, user_id)
);
SELECT jighub_rls_aplicar('oauth_org_requests', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('oauth_org_requests');
DROP TABLE oauth_org_requests;
