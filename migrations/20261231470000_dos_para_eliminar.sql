-- +goose Up
-- Eliminar para siempre un texto ajeno pide una segunda persona (internal/conv/segunda.go, DECISIONES D111).
-- purge_requests es la petición y el rastro: quién la pidió, quién la confirmó y cuándo se eliminó. Nunca el texto. target
-- dice qué se quiere eliminar («version:…», «comment:…», «title:…») y comment_id, el texto donde se reporta.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE purge_requests (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    target            text NOT NULL,
    comment_id        uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    requested_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    requested_by_name text NOT NULL,
    requested_at      timestamptz NOT NULL DEFAULT now(),
    confirmed_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    confirmed_by_name text NOT NULL DEFAULT '',
    confirmed_at      timestamptz,
    done_at           timestamptz,
    cancelled_at      timestamptz,
    cancelled_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    cancelled_by_name text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX purge_requests_open_idx ON purge_requests (project_id, target) WHERE done_at IS NULL AND cancelled_at IS NULL;
CREATE INDEX purge_requests_comment_idx ON purge_requests (comment_id);
SELECT jighub_rls_aplicar('purge_requests', 'project_id', 'projects', 'estricta');

-- Quién ocultó una discusión: quien escribió en ella no la restaura si la ocultó otra persona.
-- jighub:compatible: columna nueva que admite nulos; el binario anterior no la lee ni la escribe.
ALTER TABLE discussions ADD COLUMN hidden_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- Los avisos de una eliminación pedida: a quien escribió y a quien puede confirmarla.
-- jighub:compatible: solo admite dos valores más.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite dos valores más; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm'));

-- +goose Down
DELETE FROM conv_notices WHERE kind IN ('purge_request', 'purge_confirm');
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok'));
ALTER TABLE discussions DROP COLUMN hidden_by;
SELECT jighub_rls_quitar('purge_requests');
DROP TABLE purge_requests;
