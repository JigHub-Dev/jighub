-- +goose Up
-- Títulos de capítulo de la historia con zoom (internal/zoom): los escribe el agente de una persona o ella misma; jighub no
-- llama a ningún modelo. La fila guarda además los límites que tenía el capítulo: uno cerrado y titulado ya no se vuelve a
-- cortar aunque cambien las reglas de corte. title_es y title_en vacíos: una persona quitó el título y los agentes no lo
-- reponen. Solo se añade: la versión anterior de jighub no la mira.
CREATE TABLE chapter_titles (
    project_id      uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    first_tx        bigint      NOT NULL CHECK (first_tx > 0),
    last_tx         bigint      NOT NULL CHECK (last_tx >= first_tx), -- el último @N que había al escribirlo
    closed          boolean     NOT NULL,                             -- el capítulo ya estaba cerrado: sus límites valen
    first_landed_at timestamptz NOT NULL,                             -- si la historia se reescribe, la fila deja de casar
    title_es        text        NOT NULL CHECK (char_length(title_es) <= 80),
    title_en        text        NOT NULL CHECK (char_length(title_en) <= 80),
    written_by      uuid        REFERENCES users (id) ON DELETE SET NULL,
    by_person       boolean     NOT NULL,                             -- de una persona: un agente no lo cambia
    version         integer     NOT NULL DEFAULT 1,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, first_tx)
);
SELECT jighub_rls_aplicar('chapter_titles', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE chapter_titles;
