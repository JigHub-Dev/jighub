-- Las tareas que esperan aprobación, junto a lo demás que el vigilante anota de cada proyecto (internal/panorama). Solo la cifra.
-- jighub:compatible: columna nueva con valor por defecto; el binario anterior inserta sin nombrarla.
-- +goose Up
ALTER TABLE project_now ADD COLUMN scripts integer NOT NULL DEFAULT 0 CHECK (scripts >= 0);

-- +goose Down
ALTER TABLE project_now DROP COLUMN scripts;
