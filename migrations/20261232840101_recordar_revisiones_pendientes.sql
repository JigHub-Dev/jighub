-- +goose Up
-- Recordatorio a quien tiene pendiente revisar una propuesta que lleva días sin que pase nada. 0 días: apagado. No cierra nada.
-- jighub:compatible: columnas nuevas, con valor por omisión o nulas; el binario anterior las ignora.
ALTER TABLE proposal_settings ADD COLUMN review_reminder_days integer NOT NULL DEFAULT 0 CHECK (review_reminder_days BETWEEN 0 AND 90);
ALTER TABLE proposal_review_requests ADD COLUMN reminded_at timestamptz;

-- +goose Down
ALTER TABLE proposal_review_requests DROP COLUMN reminded_at;
ALTER TABLE proposal_settings DROP COLUMN review_reminder_days;
