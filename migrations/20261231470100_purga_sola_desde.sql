-- +goose Up
-- Desde cuándo está sola quien pidió una eliminación (conv/segunda.go): la espera cuenta desde ahí, no desde la petición.
-- Las peticiones abiertas quedan en nulo y la espera empieza cuando se repitan.
-- jighub:compatible: columna nueva que admite nulos; el binario anterior no la lee ni la escribe.
ALTER TABLE purge_requests ADD COLUMN alone_since timestamptz;

-- +goose Down
ALTER TABLE purge_requests DROP COLUMN alone_since;
