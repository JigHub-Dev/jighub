-- Con qué se pulsó «Unir» cuando una zona protegida retuvo la unión (internal/proposals/aprobar.go): al aprobarse se vuelve a preguntar
-- todo y hace falta saber con qué preguntarlo. approval es la aprobación de jig y rev la versión; trunk, el tronco corto que se injertó
-- («» si se unió sin él); auto, que fue «Unir cuando pase»; overridden, los veredictos «pido cambios» que cubría el motivo que se dio
-- (el motivo está en la conversación, aquí no se copia); token_id, session_id, grant_id, policy_id y app_scope, la credencial.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE proposal_held_merges (
    proposal_id uuid PRIMARY KEY REFERENCES proposals (id) ON DELETE CASCADE,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    approval    text NOT NULL,
    rev         integer NOT NULL CHECK (rev >= 1),
    trunk       text NOT NULL DEFAULT '',
    auto        boolean NOT NULL DEFAULT false,
    overridden  uuid[] NOT NULL DEFAULT '{}',
    token_id    uuid,
    session_id  uuid,
    grant_id    uuid,
    policy_id   uuid,
    app_scope   jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX proposal_held_merges_project ON proposal_held_merges (project_id);
SELECT jighub_rls_aplicar('proposal_held_merges', 'proposal_id', 'proposals', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('proposal_held_merges');
DROP TABLE proposal_held_merges;
