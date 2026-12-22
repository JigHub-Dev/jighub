-- +goose Up
-- Quién puso algo en una propuesta, además de quien firma cada versión: nada de eso lo aprueba él mismo en una zona protegida.
-- Las cuentas van como «user:<id>» y los autores de otro proyecto por su nombre en jig. Solo se añaden.
ALTER TABLE proposals ADD COLUMN contributors text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE proposals DROP COLUMN contributors;
