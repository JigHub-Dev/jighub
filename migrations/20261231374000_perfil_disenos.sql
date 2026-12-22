-- +goose Up
-- El diseño propio de un perfil: el borrador que se está editando, el publicado y el anterior (para deshacer). Cada uno es
-- {modo, html, css, tema, bloques} en JSON.
CREATE TABLE profile_designs (
    user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    draft      jsonb NOT NULL CHECK (octet_length(draft::text) <= 2097152),
    published  jsonb CHECK (octet_length(published::text) <= 2097152),
    previous   jsonb CHECK (octet_length(previous::text) <= 2097152),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Las imágenes de un diseño se traen al guardarlo: mirarlo no avisa a nadie de fuera.
CREATE TABLE profile_design_images (
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    src          text NOT NULL,
    content_type text NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg')),
    data         bytea NOT NULL CHECK (octet_length(data) <= 1048576),
    public       boolean NOT NULL DEFAULT false, -- solo las del diseño publicado las ve alguien que no sea su dueña
    PRIMARY KEY (user_id, hash)
);

-- +goose Down
DROP TABLE profile_design_images;
DROP TABLE profile_designs;
