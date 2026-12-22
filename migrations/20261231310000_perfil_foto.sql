-- +goose Up
-- Foto de perfil: la imagen ya recodificada por el servidor (sin metadatos), en dos tamaños. Global: es un dato de la cuenta.
-- users.avatar_url (una dirección de fuera que nunca se enseñó) queda sin uso; se borra en la versión siguiente
-- (docs/ACTUALIZAR.md «Migraciones compatibles»).
CREATE TABLE avatars (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    content_type text NOT NULL,
    large        bytea NOT NULL,
    small        bytea NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX avatars_hash_idx ON avatars (hash);
ALTER TABLE users
    ADD COLUMN company  text NOT NULL DEFAULT '',
    ADD COLUMN location text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN company, DROP COLUMN location;
DROP TABLE avatars;
