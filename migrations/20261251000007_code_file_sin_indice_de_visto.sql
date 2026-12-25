-- +goose NO TRANSACTION
-- Nadie consulta `last_seen_at` desde que el vencimiento va por `off_tip_at`: el índice solo ocupaba y se escribía en cada alta.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS code_file_seen;
SET lock_timeout = '5s';

-- +goose Down
SET lock_timeout = 0;
CREATE INDEX CONCURRENTLY IF NOT EXISTS code_file_seen ON code_file (last_seen_at);
SET lock_timeout = '5s';
