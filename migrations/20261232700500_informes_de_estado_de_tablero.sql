-- +goose Up
-- Informes de estado de un tablero (docs/diseno/INFORMES-DE-TABLERO.md): quien lo lleva dice cómo va.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE board_status_updates (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id   uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    status     text NOT NULL CHECK (status IN ('on_track', 'at_risk', 'off_track', 'complete', 'inactive')),
    body       text NOT NULL DEFAULT '' CHECK (char_length(body) <= 4000),
    starts_on  date,
    target_on  date,
    author_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (starts_on IS NULL OR target_on IS NULL OR starts_on <= target_on)
);
CREATE INDEX board_status_updates_idx ON board_status_updates (board_id, created_at DESC);
CREATE INDEX board_status_updates_author_idx ON board_status_updates (author_id);
SELECT jighub_rls_aplicar('board_status_updates', 'board_id', 'boards', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('board_status_updates');
DROP TABLE board_status_updates;
