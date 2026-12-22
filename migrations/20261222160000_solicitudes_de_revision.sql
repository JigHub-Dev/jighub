-- +goose Up
-- Solicitar revisión de un land a una persona o a un agente (como «Request reviewers» de GitHub). No bloquea nada: el
-- modelo de jig revisa después de unir. La solicitud pasa a `done` cuando quien fue pedido deja una revisión.
CREATE TABLE review_requests (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx                bigint NOT NULL,
    requested_name    text NOT NULL,
    requested_kind    text NOT NULL CHECK (requested_kind IN ('user', 'agent')),
    requested_user_id uuid REFERENCES users (id) ON DELETE SET NULL,
    requested_by_kind text NOT NULL CHECK (requested_by_kind IN ('user', 'agent', 'system')),
    requested_by_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    requested_by_name text NOT NULL,
    note              text NOT NULL DEFAULT '',
    state             text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'withdrawn')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    closed_at         timestamptz,
    closed_by         text,
    review_id         uuid REFERENCES land_reviews (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX review_requests_pending_key ON review_requests (project_id, tx, lower(requested_name)) WHERE state = 'pending';
CREATE INDEX review_requests_tx_idx ON review_requests (project_id, tx, created_at);
CREATE INDEX review_requests_name_idx ON review_requests (project_id, lower(requested_name)) WHERE state = 'pending';

-- Un aviso nuevo para «Para mirar»: te pidieron revisar un cambio. `request_id` lo ata a su solicitud: al cerrarse
-- (revisión hecha o solicitud retirada) sus avisos quedan leídos.
ALTER TABLE conv_notices ADD COLUMN request_id uuid REFERENCES review_requests (id) ON DELETE CASCADE;
CREATE INDEX conv_notices_request_idx ON conv_notices (request_id) WHERE request_id IS NOT NULL;
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'review_request';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked'));
ALTER TABLE conv_notices DROP COLUMN request_id;
DROP TABLE review_requests;
