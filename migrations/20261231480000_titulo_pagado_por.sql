-- +goose NO TRANSACTION
-- +goose Up
-- A qué cuenta se le cobró el texto de una entrada (hoy, un cambio de título sin versión): al eliminarlo se le devuelve a ella.
-- NULL: a nadie, o no se sabe (las entradas anteriores a esta columna, y entonces no se devuelve).
-- La clave ajena va aparte: con la columna, o en la misma transacción, se comprobaría con conv_events bloqueada.
ALTER TABLE conv_events ADD COLUMN IF NOT EXISTS charged_to uuid;
ALTER TABLE conv_events DROP CONSTRAINT IF EXISTS conv_events_charged_to_fkey;
-- jighub:compatible: la columna es nueva y la versión anterior no la escribe; NOT VALID no recorre la tabla
ALTER TABLE conv_events ADD CONSTRAINT conv_events_charged_to_fkey
    FOREIGN KEY (charged_to) REFERENCES users (id) ON DELETE SET NULL NOT VALID;
ALTER TABLE conv_events VALIDATE CONSTRAINT conv_events_charged_to_fkey;

-- +goose Down
ALTER TABLE conv_events DROP COLUMN charged_to;
