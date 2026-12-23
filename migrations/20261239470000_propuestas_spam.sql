-- +goose Up
-- Quien mantiene puede cerrar una propuesta ajena como spam (docs/diseno/COMUNIDAD.md, 6.8).
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE proposals DROP CONSTRAINT proposals_close_reason_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE proposals ADD CONSTRAINT proposals_close_reason_check CHECK (close_reason IN ('manual', 'author', 'superseded', 'stale', 'spam')) NOT VALID;
ALTER TABLE proposals VALIDATE CONSTRAINT proposals_close_reason_check;

-- +goose Down
UPDATE proposals SET close_reason = 'manual' WHERE close_reason = 'spam';
ALTER TABLE proposals DROP CONSTRAINT proposals_close_reason_check;
ALTER TABLE proposals ADD CONSTRAINT proposals_close_reason_check CHECK (close_reason IN ('manual', 'author', 'superseded', 'stale'));
