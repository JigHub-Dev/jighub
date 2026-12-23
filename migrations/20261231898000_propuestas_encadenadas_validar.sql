-- +goose Up
-- Aparte de la que la crea: validar en su propia transacción no bloquea las lecturas ni las escrituras de proposals.
ALTER TABLE proposals VALIDATE CONSTRAINT proposals_cadena;

-- +goose Down
SELECT 1;
