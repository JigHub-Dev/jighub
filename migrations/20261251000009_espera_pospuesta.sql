-- +goose Up
-- «Dejar para después» en lo que espera respuesta (internal/esperapormi). Es de la cuenta, no de una organización: qué cosa,
-- hasta cuándo y si tenía a alguien parado al posponerla, para devolverla si empieza a parar a alguien. Solo añade.
CREATE TABLE waiting_snoozes (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    thing      text        NOT NULL,
    until      timestamptz NOT NULL,
    stopped    boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, thing)
);

-- +goose Down
DROP TABLE waiting_snoozes;
