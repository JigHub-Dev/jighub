-- +goose Up
-- La última versión de cliente (jh, jig) vista por cuenta, para que quien administra la instalación sepa quién va atrasado
-- (docs/ADMINISTRAR.md). Solo eso: ni IP ni historial. Solo una tabla nueva: la versión anterior no la conoce. version vacía:
-- el programa no la dice.
CREATE TABLE client_versions (
    user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client  text        NOT NULL CHECK (client IN ('jh', 'jig')),
    version text        NOT NULL,
    seen_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, client)
);

-- +goose Down
DROP TABLE client_versions;
