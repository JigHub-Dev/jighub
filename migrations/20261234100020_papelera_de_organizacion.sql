-- +goose Up
-- La papelera también es de la organización: tipos de issue y propiedades de proyecto, sin proyecto ni tablero.
-- jighub:compatible: solo afloja una comprobación de una tabla que el binario anterior no lee ni escribe.
ALTER TABLE trash_entries DROP CONSTRAINT trash_entries_de_uno,
    ADD CONSTRAINT trash_entries_de_uno CHECK (project_id IS NULL OR board_id IS NULL);

-- +goose Down
DELETE FROM trash_entries WHERE project_id IS NULL AND board_id IS NULL;
ALTER TABLE trash_entries DROP CONSTRAINT trash_entries_de_uno,
    ADD CONSTRAINT trash_entries_de_uno CHECK ((project_id IS NULL) <> (board_id IS NULL));
