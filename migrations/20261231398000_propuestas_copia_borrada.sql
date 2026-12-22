-- +goose Up
-- Lo que ocupaban el contenido y el diff de un archivo de una unida cuya copia borró quien la pagaba (NULL: se guarda). Marca
-- que el diff vacío no significa «sin cambios»: se rearma desde el tronco de jig. El número sirve para apartar memoria.
ALTER TABLE proposal_changes ADD COLUMN purged_bytes bigint;

-- +goose Down
ALTER TABLE proposal_changes DROP COLUMN purged_bytes;
