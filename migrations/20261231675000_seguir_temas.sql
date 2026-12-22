-- +goose Up
-- Temas seguidos (docs/diseno/SEGUIR-UN-TEMA.md). Solo se añade. Es una preferencia de la cuenta, sin organización: como `follows`.
CREATE TABLE topic_follows (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    topic      text        NOT NULL CHECK (octet_length(topic) BETWEEN 1 AND 100),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, topic)
);
