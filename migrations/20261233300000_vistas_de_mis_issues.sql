-- +goose Up
-- Búsquedas guardadas de «Issues» entre proyectos (/issues): de una cuenta, sin proyecto ni organización
-- (internal/issues/vistas.go). Solo se añade.
CREATE TABLE user_issue_views ( -- de la cuenta: global
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text        NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 60),
    search     text        NOT NULL CHECK (char_length(search) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX user_issue_views_name_idx ON user_issue_views (user_id, lower(name));

-- +goose Down
DROP TABLE user_issue_views;
