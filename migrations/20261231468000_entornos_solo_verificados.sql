-- Entornos que solo admiten un @N ya verificado (internal/deployments, docs/diseno/despliegues.md). Solo añade.

-- +goose Up
ALTER TABLE environments ADD COLUMN verified_only boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE environments DROP COLUMN verified_only;
