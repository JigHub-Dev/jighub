-- +goose Up
-- Búsquedas de código guardadas con aviso (internal/searchwatch, docs/diseno/BUSQUEDAS-GUARDADAS.md). Solo se añade.
CREATE TABLE code_searches ( -- de la persona: global
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    query      text        NOT NULL CHECK (octet_length(query) BETWEEN 1 AND 1000),
    regex      boolean     NOT NULL DEFAULT false,
    match_case boolean     NOT NULL DEFAULT false,
    whole_word boolean     NOT NULL DEFAULT false,
    cursor     text        NOT NULL DEFAULT '', -- por qué proyecto va el repaso
    created_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz NOT NULL DEFAULT 'epoch'
);
CREATE UNIQUE INDEX code_searches_same_idx ON code_searches (user_id, md5(query), regex, match_case, whole_word);
CREATE INDEX code_searches_due_idx ON code_searches (checked_at);

-- Lo ya visto de una búsqueda en un proyecto: huellas de las líneas, nunca su texto.
CREATE TABLE code_search_state (
    search_id  uuid    NOT NULL REFERENCES code_searches (id) ON DELETE CASCADE,
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint  NOT NULL, -- @N del índice de texto que se miró
    seen       bytea   NOT NULL DEFAULT '',
    primed     boolean NOT NULL DEFAULT false,
    PRIMARY KEY (search_id, project_id)
);
CREATE INDEX code_search_state_project_idx ON code_search_state (project_id);
SELECT jighub_rls_aplicar('code_search_state', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE code_search_state;
DROP TABLE code_searches;
