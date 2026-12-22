-- El índice de texto guarda solo la punta del tronco (y un rato lo que se mira de un @N antiguo). Hasta qué punta se limpió y
-- desde cuándo mirar: la versión anterior no conoce estas columnas, así que no puede dar por hecha la limpieza. `text_bytes` es el
-- texto que guarda cada proyecto, para sumar el de la instalación sin recorrer `code_file`.

-- +goose Up
ALTER TABLE code_index_state
    ADD COLUMN swept_tx bigint NOT NULL DEFAULT 0,
    ADD COLUMN swept_at timestamptz NOT NULL DEFAULT '-infinity',
    ADD COLUMN text_bytes bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE code_index_state
    DROP COLUMN swept_tx,
    DROP COLUMN swept_at,
    DROP COLUMN text_bytes;
