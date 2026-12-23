-- +goose Up
-- jighub:compatible: columnas nuevas con valor por omisión; lo que la versión anterior escribe sigue entrando.
-- La historia de relaciones con otros proyectos (issue_parent_history) anota también lo que se quita a mano: el padre
-- (`removed`) y el bloqueador (`was_block`: child_id es el bloqueado y parent_id el que lo bloqueaba).
ALTER TABLE issue_parent_history
    ADD COLUMN was_block boolean NOT NULL DEFAULT false,
    ADD COLUMN removed   boolean NOT NULL DEFAULT false;

-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement',
                    'sub_replaced', 'dep_removed'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'dep_removed';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement',
                    'sub_replaced'));
DELETE FROM issue_parent_history WHERE was_block;
ALTER TABLE issue_parent_history DROP COLUMN was_block, DROP COLUMN removed;
