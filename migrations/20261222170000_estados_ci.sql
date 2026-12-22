-- +goose Up
-- Estados de una CI externa sobre un @N (como los «checks» de GitHub, a la manera de jig: se unió primero y la CI prueba
-- después). Una fila por (proyecto, @N, nombre): reportar de nuevo el mismo nombre la actualiza. El historial guarda cada
-- cambio de estado, resumen o enlace.
CREATE TABLE change_checks (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx                bigint NOT NULL,
    name              text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    state             text NOT NULL CHECK (state IN ('pending', 'success', 'failure', 'error')),
    summary           text NOT NULL DEFAULT '' CHECK (char_length(summary) <= 280),
    url               text NOT NULL DEFAULT '',
    reported_by_kind  text NOT NULL CHECK (reported_by_kind IN ('user', 'agent')),
    reported_by_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    reported_by_name  text NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, tx, name)
);

CREATE TABLE change_check_history (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    check_id          uuid NOT NULL REFERENCES change_checks (id) ON DELETE CASCADE,
    state             text NOT NULL,
    summary           text NOT NULL DEFAULT '',
    url               text NOT NULL DEFAULT '',
    reported_by_name  text NOT NULL,
    reported_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX change_check_history_idx ON change_check_history (check_id, reported_at);

-- +goose Down
DROP TABLE change_check_history;
DROP TABLE change_checks;
