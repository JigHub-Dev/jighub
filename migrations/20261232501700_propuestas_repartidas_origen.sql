-- Repartir una propuesta que trae un rango de otro proyecto (proposals/repartir.go): las partes conservan ese origen y comparten
-- split_group. Para «Al día», el rango cuenta como traído cuando han entrado todas las del grupo, no con la primera.
-- jighub:compatible: columna nueva que puede ser nula; el binario anterior no la escribe.
-- +goose Up
ALTER TABLE proposals ADD COLUMN split_group uuid;

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS split_group;
