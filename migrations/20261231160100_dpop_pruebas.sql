-- +goose Up
-- Pruebas DPoP ya usadas (anti-replay entre réplicas de jighub). `key` es SHA-256 de la huella de la clave y el `jti`: de la
-- instalación, sin organización. Cada fila vive unos minutos.
CREATE TABLE dpop_proofs (
    key        bytea PRIMARY KEY,
    expires_at timestamptz NOT NULL
);
CREATE INDEX dpop_proofs_expires_idx ON dpop_proofs (expires_at);

-- +goose Down
DROP TABLE dpop_proofs;
