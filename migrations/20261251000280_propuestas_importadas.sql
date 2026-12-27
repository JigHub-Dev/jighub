-- +goose Up
-- El pull request abierto de origen que entró como propuesta: su fila en pull_imports lleva tx 0 (no cuelga de ningún @N) y aquí
-- el número de la propuesta, para no traerlo dos veces.
ALTER TABLE pull_imports ADD COLUMN proposal integer;

-- +goose Down
DELETE FROM pull_imports WHERE proposal IS NOT NULL;
ALTER TABLE pull_imports DROP COLUMN proposal;
