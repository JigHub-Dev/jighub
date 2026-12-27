-- +goose NO TRANSACTION
-- Con la seguridad por filas, `words @> …` no es «leakproof» y PostgreSQL no puede usar el índice de palabras de symbol_file:
-- solo se escribía en cada alta. Se quita donde el rol de la aplicación (el que migra o, si migra un superusuario, el dueño de
-- la tabla) no es superusuario ni BYPASSRLS. Donde sí lo es, el índice se usa y se queda. La columna `words` no cambia.
-- DROP INDEX CONCURRENTLY no cabe en un bloque DO: el bloque solo lo renombra, y el borrado de después encuentra algo si se
-- renombró. Cortado a medias, se repite entero.

-- +goose Up
SET lock_timeout = '5s';
-- jighub:compatible: solo cambia el nombre de un índice que ninguna versión nombra.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('symbol_file_words') IS NOT NULL AND EXISTS (
        SELECT FROM pg_roles r, pg_class t
        WHERE t.oid = 'symbol_file'::regclass AND (r.rolname = current_user OR r.oid = t.relowner)
          AND NOT r.rolsuper AND NOT r.rolbypassrls
    ) THEN
        ALTER INDEX symbol_file_words RENAME TO symbol_file_words_sobra;
    END IF;
END $$;
-- +goose StatementEnd
DROP INDEX CONCURRENTLY IF EXISTS symbol_file_words_sobra;

-- +goose Down
SET lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    -- Una vuelta atrás cortada deja el índice a medio construir: IF NOT EXISTS lo daría por bueno.
    IF EXISTS (SELECT FROM pg_index WHERE indexrelid = to_regclass('symbol_file_words') AND NOT indisvalid) THEN
        ALTER INDEX symbol_file_words RENAME TO symbol_file_words_sobra;
    END IF;
END $$;
-- +goose StatementEnd
DROP INDEX CONCURRENTLY IF EXISTS symbol_file_words_sobra;
CREATE INDEX CONCURRENTLY IF NOT EXISTS symbol_file_words ON symbol_file USING gin (words);
