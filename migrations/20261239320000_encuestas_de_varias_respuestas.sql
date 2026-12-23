-- Encuestas de varias respuestas. Las de una siguen en discussion_poll_votes, con su clave (una fila por persona) sin tocar; las
-- de varias guardan aquí una fila por persona y opción.
-- jighub:compatible: columna con valor por defecto y tabla nueva; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE discussions ADD COLUMN poll_multiple boolean NOT NULL DEFAULT false;

CREATE TABLE discussion_poll_picks (
    discussion_id uuid NOT NULL REFERENCES discussions (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    option_id     uuid NOT NULL REFERENCES discussion_poll_options (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (option_id, user_id)
);
CREATE INDEX discussion_poll_picks_voter_idx ON discussion_poll_picks (discussion_id, user_id);
SELECT jighub_rls_aplicar('discussion_poll_picks', 'discussion_id', 'discussions', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('discussion_poll_picks');
DROP TABLE discussion_poll_picks;
ALTER TABLE discussions DROP COLUMN poll_multiple;
