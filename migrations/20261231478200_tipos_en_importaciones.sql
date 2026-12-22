-- +goose Up
-- jighub:compatible: dos columnas con valor por omisión; la versión anterior no las lee ni las escribe.
-- Lo que la importación de un archivo de issues dice de los tipos (docs/diseno/TIPOS-DE-ISSUE.md): cuántos issues entran sin
-- tipo porque aquí no hay uno con ese nombre, y cuáles eran (pocos y recortados).
ALTER TABLE issue_file_imports ADD COLUMN untyped integer NOT NULL DEFAULT 0;
ALTER TABLE issue_file_imports ADD COLUMN unknown_types text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE issue_file_imports DROP COLUMN unknown_types;
ALTER TABLE issue_file_imports DROP COLUMN untyped;
