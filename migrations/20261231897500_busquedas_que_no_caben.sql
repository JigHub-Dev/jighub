-- +goose Up
-- Una búsqueda guardada con demasiadas coincidencias en un proyecto no avisa de él: se apunta para decirlo. Solo se añade.
ALTER TABLE code_search_state ADD COLUMN cut boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE code_search_state DROP COLUMN cut;
