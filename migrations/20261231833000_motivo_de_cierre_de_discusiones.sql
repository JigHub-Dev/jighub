-- +goose Up
-- Motivo con que se cerró una discusión, como el de un issue: resuelta, desactualizada o duplicada (con el número de la original,
-- del mismo proyecto). Sin motivo sigue valiendo, así que las ya cerradas no cambian.
-- jighub:compatible: columnas opcionales nuevas; el binario anterior no las escribe (al reabrir las deja, y abierta no se leen), así que la restricción nunca le falla.
ALTER TABLE discussions
    ADD COLUMN close_reason text CHECK (close_reason IN ('resolved', 'outdated', 'duplicate')),
    ADD COLUMN duplicate_of integer,
    ADD CONSTRAINT discussions_duplicate_shape CHECK (duplicate_of IS NULL OR close_reason = 'duplicate');

-- +goose Down
ALTER TABLE discussions DROP CONSTRAINT discussions_duplicate_shape, DROP COLUMN duplicate_of, DROP COLUMN close_reason;
