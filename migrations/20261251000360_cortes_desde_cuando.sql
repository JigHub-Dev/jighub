-- +goose Up
-- Un corte puede llevar su propia hora: el de la sesión que un agente reemplaza al volver a entrar deja en pie lo firmado
-- desde ella. Sin hora, lo firmado antes de mandar el corte.
-- jighub:compatible: columna que admite nulo; el binario anterior no la escribe ni la lee.
ALTER TABLE jigd_cortes ADD COLUMN antes timestamptz;

-- +goose Down
ALTER TABLE jigd_cortes DROP COLUMN antes;
