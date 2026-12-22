-- +goose Up
-- Vistas de un tablero guardadas por persona (docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md): solo las ve su dueña.
-- jighub:compatible: tablas nuevas; el binario anterior no las lee ni las escribe.
CREATE TABLE board_user_views (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id   uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    layout     text NOT NULL CHECK (layout IN ('table', 'board', 'roadmap')),
    config     jsonb NOT NULL DEFAULT '{}' CHECK (octet_length(config::text) <= 8192),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX board_user_views_idx ON board_user_views (board_id, user_id, created_at);
CREATE INDEX board_user_views_user_idx ON board_user_views (user_id);
SELECT jighub_rls_aplicar('board_user_views', 'board_id', 'boards', 'estricta');

-- La vista en la que cada persona quiere que se abra el tablero. view_id no lleva clave foránea porque puede ser del tablero
-- (board_views) o propia (board_user_views); si ya no existe, se abre la primera.
CREATE TABLE board_view_defaults (
    board_id uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    view_id  uuid NOT NULL,
    PRIMARY KEY (board_id, user_id)
);
CREATE INDEX board_view_defaults_user_idx ON board_view_defaults (user_id);
SELECT jighub_rls_aplicar('board_view_defaults', 'board_id', 'boards', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('board_view_defaults');
DROP TABLE board_view_defaults;
SELECT jighub_rls_quitar('board_user_views');
DROP TABLE board_user_views;
