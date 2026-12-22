-- «Unir cuando pase» (docs/diseno/UNIR-CUANDO-PASE.md): una fila por propuesta mientras espera a que su verificación previa quede en
-- verde. rev es la versión que vio quien lo pidió y title_hash, la huella del título que vio (no el título: no es una copia de la
-- conversación). token_id y session_id son con qué se pidió, para volver a comprobarlo al unir.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE proposal_auto_merges (
    proposal_id    uuid PRIMARY KEY REFERENCES proposals (id) ON DELETE CASCADE,
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    rev            integer NOT NULL CHECK (rev >= 1),
    title_hash     text NOT NULL,
    requested_by   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_id       uuid,
    session_id     uuid,
    close_projects uuid[] NOT NULL DEFAULT '{}',
    close_numbers  integer[] NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (cardinality(close_projects) = cardinality(close_numbers))
);
CREATE INDEX proposal_auto_merges_project ON proposal_auto_merges (project_id);
SELECT jighub_rls_aplicar('proposal_auto_merges', 'proposal_id', 'proposals', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('proposal_auto_merges');
DROP TABLE proposal_auto_merges;
