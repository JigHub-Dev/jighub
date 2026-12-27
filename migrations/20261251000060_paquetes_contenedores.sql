-- +goose Up
-- Contenedores (internal/packages/oci*.go, docs/diseno/paquetes.md). Todo se añade.
--
-- Una capa es un archivo en JIGHUB_DATA_DIR/packages/oci/<2 hex>/<hex>, una sola vez por contenido. Estas tablas dicen qué
-- repositorio (proyecto, nombre de imagen) la tiene: nadie obtiene una capa por saber su digest.
CREATE TABLE package_blobs (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 128),
    digest     text NOT NULL CHECK (digest ~ '^sha256:[0-9a-f]{64}$'),
    size       bigint NOT NULL CHECK (size >= 0),
    touched_at timestamptz NOT NULL DEFAULT now(), -- sin manifiesto que la use, se va a las 24 h de la última subida
    PRIMARY KEY (project_id, name, digest)
);
CREATE INDEX package_blobs_digest_idx ON package_blobs (digest);
SELECT jighub_rls_aplicar('package_blobs', 'project_id', 'projects', 'estricta');

-- Las subidas de una imagen que todavía no existe: no son de ningún proyecto hasta su primer manifiesto, y solo las ve
-- quien las subió.
CREATE TABLE package_pending_blobs (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 128),
    digest     text NOT NULL CHECK (digest ~ '^sha256:[0-9a-f]{64}$'),
    size       bigint NOT NULL CHECK (size >= 0),
    uploader   uuid NOT NULL,
    touched_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, name, digest, uploader)
);
CREATE INDEX package_pending_blobs_digest_idx ON package_pending_blobs (digest);
SELECT jighub_rls_aplicar('package_pending_blobs', NULL, NULL, 'estricta');

-- Qué manifiesto (por su digest) usa qué capa.
CREATE TABLE package_manifest_uses (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name       text NOT NULL,
    manifest   text NOT NULL,
    digest     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, name, manifest, digest)
);
CREATE INDEX package_manifest_uses_digest_idx ON package_manifest_uses (project_id, name, digest);
SELECT jighub_rls_aplicar('package_manifest_uses', 'project_id', 'projects', 'estricta');

-- Las etiquetas con forma de número de versión quedan atadas a su digest: ni retirar el manifiesto ni quitar la etiqueta
-- las deja apuntar a otro (como package_numbers).
CREATE TABLE package_fixed_tags (
    org_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name   text NOT NULL,
    tag    text NOT NULL,
    digest text NOT NULL,
    PRIMARY KEY (org_id, name, tag)
);
SELECT jighub_rls_aplicar('package_fixed_tags', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE package_fixed_tags;
DROP TABLE package_manifest_uses;
DROP TABLE package_pending_blobs;
DROP TABLE package_blobs;
