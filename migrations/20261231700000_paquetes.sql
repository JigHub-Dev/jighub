-- +goose Up
-- Paquetes (internal/packages, docs/diseno/paquetes.md). Todo se añade: la versión anterior sigue funcionando.
--
-- Un paquete es de un proyecto y se llama @organización/nombre; el nombre es único por organización y formato. Los archivos
-- viven en JIGHUB_DATA_DIR/packages/<proyecto>/<id>.
CREATE TABLE packages (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    format        text NOT NULL CHECK (format ~ '^[a-z]{1,20}$'),
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 128 AND name = lower(name)),
    readme        text NOT NULL DEFAULT '',
    keep_versions integer CHECK (keep_versions BETWEEN 1 AND 1000), -- NULL: no se retira nada solo
    rev           bigint NOT NULL DEFAULT 1,                        -- sube con cada cambio (el `_rev` de npm)
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX packages_project_idx ON packages (project_id);
SELECT jighub_rls_aplicar('packages', 'project_id', 'projects', 'estricta');
CREATE UNIQUE INDEX packages_name_key ON packages (org_id, format, name);

CREATE TABLE package_versions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id      uuid NOT NULL REFERENCES packages (id) ON DELETE CASCADE,
    version         text NOT NULL CHECK (char_length(version) BETWEEN 1 AND 128),
    tx              bigint NOT NULL CHECK (tx >= 0),  -- de qué @N salió
    tx_declared     boolean NOT NULL,                 -- false: no lo dijo quien publicó y es la punta de ese momento
    manifest        jsonb NOT NULL DEFAULT '{}',
    published_by    text NOT NULL,
    published_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    published_at    timestamptz NOT NULL DEFAULT now(),
    retracted_at    timestamptz,                      -- lápida: queda el número, no el contenido
    retracted_by    text NOT NULL DEFAULT '',
    downloads       bigint NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX package_versions_key ON package_versions (package_id, version);
SELECT jighub_rls_aplicar('package_versions', 'package_id', 'packages', 'estricta');

CREATE TABLE package_files (
    id          uuid PRIMARY KEY,
    version_id  uuid NOT NULL REFERENCES package_versions (id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    size        bigint NOT NULL CHECK (size >= 0),
    sha1        text NOT NULL,
    sha256      text NOT NULL,
    sha512      text NOT NULL,
    storage_key text NOT NULL
);
CREATE UNIQUE INDEX package_files_key ON package_files (version_id, name);
SELECT jighub_rls_aplicar('package_files', 'version_id', 'package_versions', 'estricta');

CREATE TABLE package_tags (
    package_id uuid NOT NULL REFERENCES packages (id) ON DELETE CASCADE,
    tag        text NOT NULL CHECK (char_length(tag) BETWEEN 1 AND 64),
    version_id uuid NOT NULL REFERENCES package_versions (id) ON DELETE CASCADE,
    PRIMARY KEY (package_id, tag)
);
SELECT jighub_rls_aplicar('package_tags', 'package_id', 'packages', 'estricta');

-- Los números de versión gastados de una organización. No cuelga del paquete a propósito: ni retirar ni borrar el proyecto
-- libera un número para volver a publicar otra cosa con él.
CREATE TABLE package_numbers (
    org_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    format  text NOT NULL,
    name    text NOT NULL,
    version text NOT NULL,
    used_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, format, name, version)
);
SELECT jighub_rls_aplicar('package_numbers', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE package_numbers;
DROP TABLE package_tags;
DROP TABLE package_files;
DROP TABLE package_versions;
DROP TABLE packages;
