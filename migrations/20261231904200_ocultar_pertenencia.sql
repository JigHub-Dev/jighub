-- +goose Up
-- Cada miembro decide si sale en la página de su organización. Por omisión sale, como hasta ahora.
ALTER TABLE org_members ADD COLUMN concealed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_members DROP COLUMN concealed;
