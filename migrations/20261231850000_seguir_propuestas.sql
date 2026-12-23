-- +goose Up
-- Seguir o silenciar una propuesta. Usa conv_subscriptions, como los issues; suma el silencio que también calla menciones y
-- pedidos de revisión, los avisos a quien sigue, y apunta a quienes ya participan en las propuestas que existen.
-- jighub:compatible: solo admite un valor más.
ALTER TABLE conv_subscriptions DROP CONSTRAINT conv_subscriptions_state_check;
-- jighub:compatible: solo admite un valor más; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_subscriptions ADD CONSTRAINT conv_subscriptions_state_check CHECK (state IN ('subscribed', 'muted', 'muted_all'));

-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged', 'follow_closed',
                    'follow_approved', 'follow_changes', 'follow_discussion'));

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT p.project_id, 'proposal', p.number::text, u.id, 'subscribed', 'author'
FROM proposals p JOIN users u ON u.id = p.author_id
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT c.project_id, 'proposal', c.subject_key, u.id, 'subscribed', 'comment'
FROM conv_comments c JOIN users u ON u.id = c.author_id
WHERE c.subject_kind = 'proposal' AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT r.project_id, 'proposal', r.number::text, r.user_id, 'subscribed', 'assigned'
FROM proposal_review_requests r
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT n.project_id, 'proposal', n.subject_key, n.recipient_user_id, 'subscribed', 'mention'
FROM conv_notices n WHERE n.subject_kind = 'proposal' AND n.kind = 'mention' AND n.recipient_user_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- Las novedades de lo que se sigue tienen su propio interruptor de correo: quien ya se había dado de baja de todo lo dirigido a
-- su persona tampoco las recibe.
UPDATE notification_prefs SET email_off_kinds = array_append(email_off_kinds, 'seguimiento')
 WHERE email_off_kinds @> ARRAY['mencion', 'respuesta', 'revision', 'union']::text[] AND NOT ('seguimiento' = ANY(email_off_kinds));

-- +goose Down
UPDATE notification_prefs SET email_off_kinds = array_remove(email_off_kinds, 'seguimiento');
DELETE FROM conv_notices WHERE kind IN ('follow_comment', 'follow_version', 'follow_merged', 'follow_closed', 'follow_approved', 'follow_changes');
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm', 'stale', 'follow_discussion'));
DELETE FROM conv_subscriptions WHERE subject_kind = 'proposal';
ALTER TABLE conv_subscriptions DROP CONSTRAINT conv_subscriptions_state_check;
ALTER TABLE conv_subscriptions ADD CONSTRAINT conv_subscriptions_state_check CHECK (state IN ('subscribed', 'muted'));
