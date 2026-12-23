-- +goose Up
-- Lo que falta por meter en un grupo SCIM que se da de alta por tandas. Se anota con la primera y se vacía con cada una: si
-- el alta se corta, la cola la completa. Sin clave ajena hacia users: quien ya no puede entrar se descarta al completarlo, y
-- un borrado de cuenta no espera a esta fila.
CREATE TABLE scim_group_rest (
    team_id uuid PRIMARY KEY,
    org_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    token_id uuid NOT NULL REFERENCES scim_tokens (id) ON DELETE CASCADE,
    pending uuid[] NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE
);

SELECT jighub_rls_aplicar('scim_group_rest', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE scim_group_rest;
