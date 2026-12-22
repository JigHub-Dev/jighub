-- +goose Up
-- Seguir o silenciar una discusión. Usa conv_subscriptions, como los issues; suma el aviso de comentario nuevo a quien la
-- sigue y apunta a quienes ya participan en las discusiones que existen. La lista incluye los avisos `follow_*` de las
-- propuestas para no quitárselos a la migración que los añade.
-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged', 'follow_closed',
                    'follow_approved', 'follow_changes', 'follow_discussion'));

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT d.project_id, 'discussion', d.number::text, u.id, 'subscribed', 'author'
FROM discussions d JOIN users u ON u.id = d.author_id
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT c.project_id, 'discussion', c.subject_key, u.id, 'subscribed', 'comment'
FROM conv_comments c JOIN users u ON u.id = c.author_id
WHERE c.subject_kind = 'discussion' AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT n.project_id, 'discussion', n.subject_key, n.recipient_user_id, 'subscribed', 'mention'
FROM conv_notices n WHERE n.subject_kind = 'discussion' AND n.kind = 'mention' AND n.recipient_user_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'follow_discussion';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged', 'follow_closed',
                    'follow_approved', 'follow_changes'));
DELETE FROM conv_subscriptions WHERE subject_kind = 'discussion';
