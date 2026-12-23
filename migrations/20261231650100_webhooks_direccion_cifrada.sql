-- +goose Up
-- La dirección de un webhook, cifrada con la clave maestra (docs/diseno/WEBHOOKS-DIRECCION-CIFRADA.md). Las que ya había las
-- cifra la aplicación justo después de las migraciones (webhooks.PasoDirecciones): hace falta la clave, y vacía `url`.
-- jighub:corte: en el mismo arranque se vacía webhooks.url y la versión anterior entrega leyendo esa columna
ALTER TABLE webhooks ADD COLUMN url_sealed bytea;
-- La máquina de destino, sin ruta ni credenciales: la usan los avisos que no tienen la clave.
ALTER TABLE webhooks ADD COLUMN url_host text NOT NULL DEFAULT '';

-- +goose Down
-- Quita también las direcciones ya cifradas: no hay vuelta sin restaurar el respaldo.
ALTER TABLE webhooks DROP COLUMN url_host;
ALTER TABLE webhooks DROP COLUMN url_sealed;
