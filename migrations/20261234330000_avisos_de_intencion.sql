-- +goose Up
-- Avisos de intención (internal/autoria, docs/diseno/QUIEN-ESTA-EN-UNA-RUTA.md): «voy a tocar X», con caducidad corta. Es una
-- reserva blanda: no bloquea nada. Aditiva.
CREATE TABLE path_intents (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta del token que avisó
    agent      text NOT NULL CHECK (char_length(agent) BETWEEN 1 AND 100),
    path       text NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 400),
    note       text NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
-- md5: una ruta larga no engorda la clave. Repetir el aviso lo renueva.
CREATE UNIQUE INDEX path_intents_one ON path_intents (project_id, user_id, lower(agent), md5(path));
CREATE INDEX path_intents_live ON path_intents (project_id, expires_at);
SELECT jighub_rls_aplicar('path_intents', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('path_intents');
DROP TABLE path_intents;
