-- +goose Up
-- Temas y colecciones en Explorar (docs/diseno/COMUNIDAD.md §5, docs/COMUNIDAD-WEB.md).
-- Los temas ya existen en `projects.topics`; aquí solo se añade su descripción opcional (la escribe la administración de la instalación).

CREATE TABLE topic_info (
    topic       text PRIMARY KEY CHECK (char_length(topic) BETWEEN 2 AND 30),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Una colección curada: título, descripción y una lista ordenada de proyectos. org_id NULL = de la administración de la instalación;
-- si no, de una organización (la curan sus dueños). Una sola dirección por colección (`/explorar/colecciones/{slug}`) en toda la instalación.
CREATE TABLE collections (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,59}$' AND slug <> 'nueva'),
    org_id      uuid REFERENCES organizations (id) ON DELETE CASCADE,
    title       text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 80),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX collections_org_idx ON collections (org_id) WHERE org_id IS NOT NULL;

-- Solo se admiten proyectos públicos listados al guardar, y al leer se vuelven a filtrar (un proyecto puede dejar de serlo).
CREATE TABLE collection_items (
    collection_id uuid NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    position      integer NOT NULL,
    PRIMARY KEY (collection_id, project_id)
);
CREATE INDEX collection_items_project_idx ON collection_items (project_id);

-- +goose Down
DROP TABLE collection_items;
DROP TABLE collections;
DROP TABLE topic_info;
