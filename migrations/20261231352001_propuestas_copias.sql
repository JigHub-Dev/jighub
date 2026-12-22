-- +goose Up
-- Copia que jighub volvió a guardar de un archivo idéntico que quien paga ya paga en la misma propuesta (poner al día, aplicar
-- una sugerencia): no se le cobra otra vez. Solo se añade.
ALTER TABLE proposal_changes ADD COLUMN reused boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposal_changes DROP COLUMN reused;
