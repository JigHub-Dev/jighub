-- +goose Up
-- Moderación de conversaciones (COMUNIDAD §6.8): ocultar un comentario con su motivo (no se borra: quien modera lo ve y lo restaura)
-- y bloquear el hilo de un sujeto (un cambio, una propuesta) para que solo comenten quienes lo mantienen. Tabla aparte de
-- conv_comments: el módulo de conversación sigue sin saber de moderadores y el cambio es aditivo.
CREATE TABLE conv_moderation (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('hidden', 'locked')),
    comment_id   uuid REFERENCES conv_comments (id) ON DELETE CASCADE, -- solo en 'hidden'
    reason       text NOT NULL DEFAULT '' CHECK (reason IN ('', 'spam', 'abuso', 'fuera-de-tema', 'resuelto', 'ruido', 'acalorado')),
    by_id        uuid REFERENCES users (id) ON DELETE SET NULL,
    by_name      text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT conv_moderation_shape CHECK ((kind = 'hidden') = (comment_id IS NOT NULL))
);
CREATE UNIQUE INDEX conv_moderation_hidden_key ON conv_moderation (comment_id) WHERE kind = 'hidden';
CREATE UNIQUE INDEX conv_moderation_locked_key ON conv_moderation (project_id, subject_kind, subject_key) WHERE kind = 'locked';
CREATE INDEX conv_moderation_subject_idx ON conv_moderation (project_id, subject_kind, subject_key);

-- +goose Down
DROP TABLE conv_moderation;
