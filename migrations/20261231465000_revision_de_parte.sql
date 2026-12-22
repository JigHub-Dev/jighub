-- +goose Up
-- by_party: quien revisó tenía parte en el cambio. Su reparo resuelto no lo deja como revisado por otra persona.
ALTER TABLE land_reviews ADD COLUMN by_party boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE land_reviews DROP COLUMN by_party;
