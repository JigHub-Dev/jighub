-- +goose Up
-- Regla de tablero «al proponer» (docs/TABLEROS.md, «Automatización»): un evento más en board_rules.
-- jighub:compatible: solo admite un valor más.
ALTER TABLE board_rules DROP CONSTRAINT board_rules_trigger_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando, y la fila nueva la ignora.
ALTER TABLE board_rules ADD CONSTRAINT board_rules_trigger_check CHECK (trigger IN ('added', 'closed', 'reopened', 'assigned', 'proposed'));

-- +goose Down
DELETE FROM board_rules WHERE trigger = 'proposed';
ALTER TABLE board_rules DROP CONSTRAINT board_rules_trigger_check;
ALTER TABLE board_rules ADD CONSTRAINT board_rules_trigger_check CHECK (trigger IN ('added', 'closed', 'reopened', 'assigned'));
