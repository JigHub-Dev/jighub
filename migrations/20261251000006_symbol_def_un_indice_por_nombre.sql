-- +goose NO TRANSACTION
-- Un índice por nombre en vez de dos: sirve la búsqueda por prefijo (name_lower) y la de un nombre exacto (name_lower y name).
-- Cada definición escribe una entrada menos. Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las
-- escrituras; el primer DROP quita el resto inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS symbol_def_by_name;
CREATE INDEX CONCURRENTLY symbol_def_by_name ON symbol_def (project_id, name_lower text_pattern_ops, name);
DROP INDEX CONCURRENTLY IF EXISTS symbol_def_name;
DROP INDEX CONCURRENTLY IF EXISTS symbol_def_prefix;
SET lock_timeout = '5s';

-- +goose Down
SET lock_timeout = 0;
CREATE INDEX CONCURRENTLY IF NOT EXISTS symbol_def_name ON symbol_def (project_id, name, tx);
CREATE INDEX CONCURRENTLY IF NOT EXISTS symbol_def_prefix ON symbol_def (project_id, name_lower text_pattern_ops);
DROP INDEX CONCURRENTLY IF EXISTS symbol_def_by_name;
SET lock_timeout = '5s';
