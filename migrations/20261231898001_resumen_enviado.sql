-- Cuándo se preparó el último resumen de «Hoy» que sí tenía algo: el semanal solo escribe si hay algo posterior.
-- jighub:compatible: columna nueva que admite nulo; el binario anterior no la nombra.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN summary_sent_at timestamptz;

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN summary_sent_at;
