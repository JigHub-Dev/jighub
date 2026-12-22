-- +goose Up
-- Los logos se guardan recodificados; los anteriores (false) se recodifican la primera vez que se sirven.
ALTER TABLE oauth_apps ADD COLUMN logo_clean boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE oauth_apps DROP COLUMN logo_clean;
