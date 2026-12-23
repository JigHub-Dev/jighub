-- +goose Up
-- La licencia que el archivo de bloqueo escribe de cada paquete (internal/deps/lockfile/license.go).
ALTER TABLE deps_package ADD COLUMN license text NOT NULL DEFAULT '';
-- Los archivos que la traen se vuelven a leer: se marca cada uno como no leído y su proyecto como atrasado.
UPDATE deps_state SET tx = tx - 1 WHERE tx > 0
    AND project_id IN (SELECT project_id FROM deps_file WHERE path ~ '(^|/)(package-lock\.json|npm-shrinkwrap\.json|composer\.lock)$');
UPDATE deps_file SET tx = 0 WHERE path ~ '(^|/)(package-lock\.json|npm-shrinkwrap\.json|composer\.lock)$';

-- +goose Down
ALTER TABLE deps_package DROP COLUMN license;
