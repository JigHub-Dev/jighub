-- +goose Up
-- jighub:compatible: tabla nueva y vacía; sin filas nada cambia y la versión anterior no la lee.

-- Desde qué direcciones se usa lo de una organización (docs/diseno/redes-de-organizacion.md). Sin fila, sin límite. Los
-- rangos van canónicos, en notación CIDR (authz.ParseNetwork).
CREATE TABLE org_networks (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    cidrs      text[] NOT NULL CHECK (cardinality(cidrs) BETWEEN 1 AND 100),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

SELECT jighub_rls_aplicar('org_networks', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('org_networks');
DROP TABLE org_networks;
