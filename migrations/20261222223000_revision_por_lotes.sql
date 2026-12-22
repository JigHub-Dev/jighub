-- +goose Up
-- Revisión por lotes (como «Start a review» de GitHub): un comentario por línea puede quedar «pendiente» hasta que su autor
-- envía la revisión. Mientras pending_by tiene valor, solo ese usuario ve el comentario: no avisa a nadie, no deja referencias
-- cruzadas ni suscripciones y no cuenta en las listas. Al enviar, pending_by pasa a NULL (y created_at a la hora del envío).
-- Cambio aditivo: los comentarios existentes quedan publicados.
ALTER TABLE conv_comments ADD COLUMN pending_by uuid REFERENCES users (id) ON DELETE CASCADE;
-- Solo los hilos nuevos por línea pueden ser pendientes (las respuestas y la descripción no).
ALTER TABLE conv_comments ADD CONSTRAINT conv_comments_pending_root CHECK (pending_by IS NULL OR (role = 'comment' AND thread_id IS NULL AND anchor_path IS NOT NULL));
CREATE INDEX conv_comments_pending_idx ON conv_comments (pending_by, project_id, subject_kind, subject_key) WHERE pending_by IS NOT NULL;

-- +goose Down
DROP INDEX conv_comments_pending_idx;
ALTER TABLE conv_comments DROP CONSTRAINT conv_comments_pending_root;
ALTER TABLE conv_comments DROP COLUMN pending_by;
