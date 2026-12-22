-- +goose Up
-- Quién creó cada organización y cuál es el espacio personal de cada quien: con eso se cuenta el límite de organizaciones
-- gratis por persona (internal/accounts/espacios.go). Global: es un dato de la persona y se consulta a través de sus
-- organizaciones; por eso la columna no se llama org_id, que en el inventario de RLS marca los datos de una organización.
CREATE TABLE org_origins (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    created_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    personal   boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX org_origins_created_by_idx ON org_origins (created_by);
CREATE UNIQUE INDEX org_origins_personal_idx ON org_origins (created_by) WHERE personal;

-- +goose Down
DROP TABLE org_origins;
