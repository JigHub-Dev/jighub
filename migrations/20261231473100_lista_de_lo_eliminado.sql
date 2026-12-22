-- +goose Up
-- Qué líneas de la lista de lo eliminado para siempre (<JIGHUB_DATA_DIR>/purgados, internal/purgados) ya están hechas en esta
-- base: identificadores y fechas, nunca el texto. Es de la instalación, sin organización.
-- jighub:compatible: tabla nueva; el binario anterior no la lee.
CREATE TABLE purged_log (
    line     text PRIMARY KEY,
    added_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE purged_log;
