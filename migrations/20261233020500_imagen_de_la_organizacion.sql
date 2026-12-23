-- +goose Up
-- La imagen de una organización: ya recodificada por el servidor (sin metadatos), en dos tamaños, como la foto de perfil.
CREATE TABLE org_images (
    org_id       uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    content_type text NOT NULL,
    large        bytea NOT NULL,
    small        bytea NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

SELECT jighub_rls_aplicar('org_images', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_images;
