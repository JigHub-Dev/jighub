-- +goose Up
-- La revisión de claves viene apagada y la enciende quien la quiera (internal/claves). Quien no tiene fila cuenta como apagado;
-- las filas que ya hay se respetan.
ALTER TABLE secret_settings ALTER COLUMN detect SET DEFAULT false;

-- +goose Down
ALTER TABLE secret_settings ALTER COLUMN detect SET DEFAULT true;
