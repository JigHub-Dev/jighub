-- +goose Up
-- Adjuntos manuales de una versión (binarios compilados, firmas…) y contador de descargas por archivo.
--
-- El archivo vive en JIGHUB_DATA_DIR/releases/<proyecto>/<versión>/adjuntos/<id> (con su <id>.sha256 al lado); aquí quedan el
-- nombre con el que se descarga, su tipo MIME, el tamaño y la suma SHA-256 calculada mientras se subía.
CREATE TABLE release_attachments (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    release_id     uuid NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    mime           text NOT NULL DEFAULT 'application/octet-stream',
    size           bigint NOT NULL CHECK (size >= 0),
    sha256         text NOT NULL,
    storage_key    text NOT NULL,
    uploaded_by    text NOT NULL,
    uploaded_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    uploaded_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX release_attachments_name_key ON release_attachments (release_id, lower(name));

-- Descargas completas por archivo de una versión (los tar.gz y zip generados y los adjuntos), solo el contador: nada de IPs
-- ni de quién descargó.
CREATE TABLE release_downloads (
    release_id uuid NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    name       text NOT NULL,
    count      bigint NOT NULL DEFAULT 0,
    last_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (release_id, name)
);

-- +goose Down
DROP TABLE release_downloads;
DROP TABLE release_attachments;
