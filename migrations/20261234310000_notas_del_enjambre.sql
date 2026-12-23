-- Notas del enjambre (docs/diseno/NOTAS-DEL-ENJAMBRE.md): algo corto que un agente o una persona deja para quien venga
-- después a trabajar en el proyecto, o en una carpeta o archivo suyo. Caduca, se puede retirar («ya no vale») y una persona
-- la puede fijar: fijada no caduca.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE swarm_notes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path         text NOT NULL DEFAULT '' CHECK (char_length(path) <= 300),   -- '': todo el proyecto
    body         text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 400),
    hidden       boolean NOT NULL DEFAULT false,                              -- se quitó texto oculto
    agent        text NOT NULL DEFAULT '',                                    -- nombre con que trabaja; '': una persona
    author       uuid REFERENCES users (id) ON DELETE SET NULL,               -- la cuenta del token o de la sesión
    author_name  text NOT NULL,
    owner        uuid NOT NULL,                                               -- quien responde (persona u organización)
    pinned       boolean NOT NULL DEFAULT false,
    pinned_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    obsolete_at  timestamptz,
    obsolete_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    obsolete_why text NOT NULL DEFAULT '' CHECK (char_length(obsolete_why) <= 200),
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);
CREATE INDEX swarm_notes_project ON swarm_notes (project_id, created_at);
CREATE INDEX swarm_notes_author ON swarm_notes (author) WHERE author IS NOT NULL;
SELECT jighub_rls_aplicar('swarm_notes', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('swarm_notes');
DROP TABLE swarm_notes;
