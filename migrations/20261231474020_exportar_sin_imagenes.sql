-- +goose Up
-- Exportar los issues «sin imágenes», y cuántas van y cuántas quedan fuera (internal/issueexport).
ALTER TABLE issue_exports ADD COLUMN without_images boolean NOT NULL DEFAULT false;
ALTER TABLE issue_exports ADD COLUMN images integer NOT NULL DEFAULT 0;
ALTER TABLE issue_exports ADD COLUMN images_left integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE issue_exports DROP COLUMN images_left;
ALTER TABLE issue_exports DROP COLUMN images;
ALTER TABLE issue_exports DROP COLUMN without_images;
