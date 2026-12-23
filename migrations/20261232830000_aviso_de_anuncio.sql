-- +goose Up
-- Aviso nuevo en la bandeja: un anuncio en un proyecto que observas con «todo».
-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'announcement';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted'));
