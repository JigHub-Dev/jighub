-- «Llevar al unirse» (docs/diseno/LLEVAR-AL-UNIR.md): los troncos de versión a los que se pidió llevar una propuesta cuando entre en
-- principal. requested_by y token_id, session_id, grant_id y app_scope son quién lo pidió y con qué, para volver a comprobar su
-- permiso al llevarla. as_tx es el @K del tronco de destino; reason, por qué no entró.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE proposal_backports (
    proposal_id  uuid NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trunk        text NOT NULL,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_id     uuid,
    session_id   uuid,
    grant_id     uuid,
    app_scope    jsonb,
    state        text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'done', 'held', 'failed')),
    as_tx        bigint,
    reason       text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proposal_id, trunk)
);
CREATE INDEX proposal_backports_project ON proposal_backports (project_id);
CREATE INDEX proposal_backports_waiting ON proposal_backports (updated_at) WHERE state = 'waiting';
SELECT jighub_rls_aplicar('proposal_backports', 'proposal_id', 'proposals', 'estricta');
SELECT jighub_proyecto_propio('proposal_backports', 'project_id');

-- +goose Down
SELECT jighub_rls_quitar('proposal_backports');
DROP TABLE proposal_backports;
