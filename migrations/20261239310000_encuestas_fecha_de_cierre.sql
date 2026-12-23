-- +goose Up
-- Fecha de cierre opcional de una encuesta. Pasada, no admite votos: se comprueba al leer y al votar (community.PollEnded).
ALTER TABLE discussions ADD COLUMN poll_closes_at timestamptz;

-- +goose Down
ALTER TABLE discussions DROP COLUMN poll_closes_at;
