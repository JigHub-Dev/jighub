-- +goose Up
-- Los adjuntos que no son imágenes, copiados del origen al importar (docs/MIGRACION.md). Viven en issue_images para que
-- valga lo mismo que para las imágenes: permiso del texto que los publica, espacio de quien importa, cuarentena y borrado.
-- Con file_name la fila es un archivo y se entrega siempre como descarga, sea lo que sea.
ALTER TABLE issue_images ADD COLUMN file_name text;
-- jighub:compatible: la restricción nueva admite todo lo que admitía la anterior; la versión anterior solo escribe imágenes
ALTER TABLE issue_images DROP CONSTRAINT issue_images_mime_check;
-- jighub:compatible: las filas que escribe la versión anterior la cumplen, y NOT VALID no recorre la tabla
ALTER TABLE issue_images ADD CONSTRAINT issue_images_tipo_check CHECK (
    CASE WHEN file_name IS NULL THEN mime IN ('image/png', 'image/jpeg') ELSE mime = 'application/octet-stream' END) NOT VALID;

-- +goose Down
DELETE FROM issue_images WHERE file_name IS NOT NULL;
ALTER TABLE issue_images DROP CONSTRAINT issue_images_tipo_check;
ALTER TABLE issue_images ADD CONSTRAINT issue_images_mime_check CHECK (mime IN ('image/png', 'image/jpeg'));
ALTER TABLE issue_images DROP COLUMN file_name;
