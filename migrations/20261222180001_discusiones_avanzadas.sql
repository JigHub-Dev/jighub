-- +goose Up
-- Discusiones avanzadas (docs/COMUNIDAD-WEB.md): votos a favor, encuestas, convertir en issue y categorías editables.
-- Todo aditivo: columnas con valor por defecto y tablas nuevas.

ALTER TABLE discussion_categories
    ADD COLUMN archived boolean NOT NULL DEFAULT false; -- una archivada no admite discusiones nuevas; las que tiene se siguen viendo

ALTER TABLE discussions
    ADD COLUMN poll            boolean NOT NULL DEFAULT false, -- tiene opciones de encuesta
    ADD COLUMN poll_closed     boolean NOT NULL DEFAULT false, -- quien mantiene cerró los votos
    ADD COLUMN converted_issue integer;                        -- número del issue en que se convirtió (la discusión queda cerrada)

-- Votos a favor. target_id es el id de la discusión (voto a la discusión) o el de un comentario de su conversación (voto a una
-- respuesta); los dos son uuid y no chocan. Un voto por cuenta y destino. Solo votan personas: lo comprueba el servicio.
CREATE TABLE discussion_votes (
    discussion_id uuid NOT NULL REFERENCES discussions (id) ON DELETE CASCADE,
    target_id     uuid NOT NULL,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (target_id, user_id)
);
CREATE INDEX discussion_votes_discussion_idx ON discussion_votes (discussion_id);

-- Encuestas: de 2 a 6 opciones por discusión (el servicio lo exige) y un voto por persona.
CREATE TABLE discussion_poll_options (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    discussion_id uuid NOT NULL REFERENCES discussions (id) ON DELETE CASCADE,
    position      integer NOT NULL,
    label         text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 100)
);
CREATE UNIQUE INDEX discussion_poll_options_position_key ON discussion_poll_options (discussion_id, position);

CREATE TABLE discussion_poll_votes (
    discussion_id uuid NOT NULL REFERENCES discussions (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    option_id     uuid NOT NULL REFERENCES discussion_poll_options (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (discussion_id, user_id)
);
CREATE INDEX discussion_poll_votes_option_idx ON discussion_poll_votes (option_id);

-- +goose Down
DROP TABLE discussion_poll_votes;
DROP TABLE discussion_poll_options;
DROP TABLE discussion_votes;
ALTER TABLE discussions DROP COLUMN converted_issue, DROP COLUMN poll_closed, DROP COLUMN poll;
ALTER TABLE discussion_categories DROP COLUMN archived;
