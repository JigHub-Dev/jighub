-- jighub:compatible: columna nueva sin valor; una versión anterior no la lee ni la escribe.
-- Cuándo se volvió a convertir un issue cuya conversión se había deshecho (docs/COMUNIDAD-WEB.md): deshacer otra vez mira esa hora.
-- +goose Up
ALTER TABLE discussions ADD COLUMN IF NOT EXISTS from_issue_at timestamptz;

-- +goose Down
ALTER TABLE discussions DROP COLUMN from_issue_at;
