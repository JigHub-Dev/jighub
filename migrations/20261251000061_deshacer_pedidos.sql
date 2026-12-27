-- +goose Up
-- Deshacer un pedido entero (internal/revert, pedido.go): qué se pidió deshacer, qué cambios son y por dónde va. La verdad de
-- lo deshecho es el tronco; estas filas dicen dónde se paró y qué reversión hizo cada uno, para seguir y para rehacer. Todo se
-- añade.
CREATE TABLE request_undos (
    id                uuid        PRIMARY KEY,
    project_id        uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    source_kind       text        NOT NULL CHECK (source_kind IN ('issue', 'task', 'redo')),
    source            text        NOT NULL, -- número de issue, tarea de jig o el id que se rehace
    state             text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done', 'redone')),
    motive            text        NOT NULL,
    allow_mass_delete boolean     NOT NULL DEFAULT false,
    accepted_later    bigint[]    NOT NULL DEFAULT '{}', -- posteriores de otros que ya se enseñaron al confirmar
    holder            uuid,                              -- quién lo está ejecutando ahora
    lease_until       timestamptz,
    stopped_tx        bigint      NOT NULL DEFAULT 0,
    stopped_why       text        NOT NULL DEFAULT '',
    created_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX request_undos_project_idx ON request_undos (project_id, created_at DESC);
-- Uno sin terminar por origen, y uno solo en marcha por proyecto.
CREATE UNIQUE INDEX request_undos_open_idx ON request_undos (project_id, source_kind, source) WHERE state = 'open';
CREATE UNIQUE INDEX request_undos_running_idx ON request_undos (project_id) WHERE holder IS NOT NULL;
SELECT jighub_rls_aplicar('request_undos', 'project_id', 'projects', 'estricta');

CREATE TABLE request_undo_steps (
    undo_id    uuid   NOT NULL REFERENCES request_undos (id) ON DELETE CASCADE,
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    why        text   NOT NULL DEFAULT '', -- por qué es del pedido: fixes | refs | task | redo
    state      text   NOT NULL DEFAULT 'todo' CHECK (state IN ('todo', 'trying', 'done', 'pending', 'omitted')),
    new_tx     bigint NOT NULL DEFAULT 0, -- la reversión que hizo este deshacer
    approval   text   NOT NULL DEFAULT '',
    PRIMARY KEY (undo_id, tx)
);
SELECT jighub_rls_aplicar('request_undo_steps', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE request_undo_steps;
DROP TABLE request_undos;
