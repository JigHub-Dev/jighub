-- +goose Up
-- El aviso del saludo a quien contribuye por primera vez (conv/saludo.go).
-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement',
                    'sub_replaced', 'dep_removed', 'welcome'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'welcome';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement',
                    'sub_replaced', 'dep_removed'));
