-- Una propuesta «Deshacer #N» ya unida cuyo diff es el contrario del de #N: tx es el @N con el que entró y of_tx el que deshace.
-- Entra en jig como un `land` cualquiera; sin esto, los issues que cerró el original seguirían cerrados.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE proposal_undos (
    proposal_id uuid PRIMARY KEY REFERENCES proposals (id) ON DELETE CASCADE,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx          bigint NOT NULL,
    of_tx       bigint NOT NULL
);
CREATE INDEX proposal_undos_of ON proposal_undos (project_id, of_tx);
SELECT jighub_rls_aplicar('proposal_undos', 'proposal_id', 'proposals', 'estricta');
SELECT jighub_proyecto_propio('proposal_undos', 'project_id');

-- +goose Down
SELECT jighub_rls_quitar('proposal_undos');
DROP TABLE proposal_undos;
