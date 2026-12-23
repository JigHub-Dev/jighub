-- +goose Up
-- Un token puede limitarse a apuntar y mover despliegues solo en unos entornos, por nombre (docs/diseno/despliegues.md). Nulo:
-- en todos. Solo resta. Todo se añade.
ALTER TABLE api_tokens
    ADD COLUMN deploy_environments text[] CHECK (deploy_environments IS NULL OR cardinality(deploy_environments) BETWEEN 1 AND 10);

-- +goose Down
ALTER TABLE api_tokens DROP COLUMN deploy_environments;
