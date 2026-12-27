-- +goose NO TRANSACTION
-- Buscar los manifiestos de un proyecto recorría todos sus archivos: LIKE no es «leakproof» y un patrón de final de nombre no
-- cabe en el índice por nombre. Este índice parcial guarda solo los que se reconocen por patrón; la consulta repite su
-- condición tal cual (lockfile.PorPatron) para que PostgreSQL lo elija. Los de nombre exacto siguen por path_current_name.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS path_current_manifiestos;
CREATE INDEX CONCURRENTLY path_current_manifiestos ON path_current (project_id)
    WHERE live AND name_lower ~ '\.(csproj|fsproj|vbproj|gemspec|versions\.toml)$|globalusings\.cs$|^requirements.*\.txt$';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS path_current_manifiestos;
