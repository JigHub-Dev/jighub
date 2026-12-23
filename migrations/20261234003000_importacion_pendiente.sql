-- +goose Up
-- Un issue importado queda «pendiente» mientras le falte algo que se hace después de guardarlo (sus relaciones o sus
-- `#N`): si la importación se corta, la siguiente lo completa aunque en el origen no haya cambiado.
ALTER TABLE issue_imports ADD COLUMN pending boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE issue_imports DROP COLUMN pending;
