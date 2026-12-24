-- Hasta qué @N está completo el índice de símbolos, para mirar solo lo posterior y no todas las rutas de la historia en cada
-- cambio. symbol_tx 0: hay que mirar entero. symbol_files y symbol_bytes son las cuentas del tope en ese @N; symbol_rules, con
-- qué reglas se completó; symbol_epoch sube cada vez que se invalida.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.

-- +goose Up
ALTER TABLE trunk_index_state
    ADD COLUMN symbol_tx    bigint NOT NULL DEFAULT 0,
    ADD COLUMN symbol_files bigint NOT NULL DEFAULT 0,
    ADD COLUMN symbol_bytes bigint NOT NULL DEFAULT 0,
    ADD COLUMN symbol_rules text   NOT NULL DEFAULT '',
    ADD COLUMN symbol_epoch bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE trunk_index_state
    DROP COLUMN symbol_tx,
    DROP COLUMN symbol_files,
    DROP COLUMN symbol_bytes,
    DROP COLUMN symbol_rules,
    DROP COLUMN symbol_epoch;
