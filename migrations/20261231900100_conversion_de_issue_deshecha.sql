-- jighub:compatible: columna nueva con valor por omisión; una versión anterior no la lee ni la escribe.
-- Deshacer la conversión de un issue en discusión (docs/COMUNIDAD-WEB.md). from_issue se queda: el enlace y lo que arrastra
-- (ocultar y purgar la copia del texto) siguen valiendo; solo deja de contar como issue convertido.
-- +goose Up
ALTER TABLE discussions ADD COLUMN IF NOT EXISTS from_issue_undone boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE discussions DROP COLUMN from_issue_undone;
