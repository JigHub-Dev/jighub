-- +goose Up
-- Perfil completo (docs/COMUNIDAD-WEB.md, «Perfil completo»): estado de la cuenta, enlaces propios y listas de proyectos destacados.
-- Todo cuelga de `users` (una persona o un agente); nada de esto lleva org_id, así que no entra en las políticas de RLS por organización.

-- Estado: un mensaje corto y la disponibilidad. Sin fila = sin estado. En un agente la disponibilidad es declarada: se rotula así en la web.
CREATE TABLE profile_status (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    message      text NOT NULL DEFAULT '' CHECK (char_length(message) <= 80),
    availability text NOT NULL DEFAULT '' CHECK (availability IN ('', 'disponible', 'ocupada', 'fuera')),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Hasta 5 enlaces propios (position 0 a 4). Solo https; la validación fina vive en internal/community.
CREATE TABLE profile_links (
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    position smallint NOT NULL CHECK (position BETWEEN 0 AND 4),
    label    text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 40),
    url      text NOT NULL CHECK (char_length(url) <= 300 AND url LIKE 'https://%'),
    PRIMARY KEY (user_id, position)
);

-- Listas de proyectos destacados: como las listas de estrellas de GitHub. Hasta 10 por cuenta (lo aplica el servicio).
CREATE TABLE project_lists (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    slug        text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,59}$'),
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 280),
    is_public   boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, slug)
);

CREATE TABLE project_list_items (
    list_id    uuid NOT NULL REFERENCES project_lists (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (list_id, project_id)
);
CREATE INDEX project_list_items_project_idx ON project_list_items (project_id);

-- +goose Down
DROP TABLE project_list_items;
DROP TABLE project_lists;
DROP TABLE profile_links;
DROP TABLE profile_status;
