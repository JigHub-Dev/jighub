-- Veredictos de una propuesta (docs/diseno/REVISAR-PROPUESTAS.md). Una fila por envío: rev es la versión revisada. El resumen no
-- está aquí sino en el comentario que enlaza comment_id, que se modera y se purga como cualquier otro. token_id es el token con
-- el que se opinó, para volver a mirar su alcance al unir; limited, que la credencial no alcanzaba para unir. closed_* lo llena
-- retirar (quien opinó) o descartar (quien mantiene, con motivo). related dice que, después de opinar, esa persona puso algo en la
-- propuesta: la lista no enseña su visto bueno sin mirar fila a fila; al unir se vuelve a comprobar de todos modos.
-- jighub:compatible: tabla nueva y dos columnas con valor por defecto; el binario anterior no las lee ni las escribe.
-- +goose Up
CREATE TABLE proposal_verdicts (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    proposal_id   uuid NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    reviewer_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    rev           integer NOT NULL CHECK (rev >= 1),
    verdict       text NOT NULL CHECK (verdict IN ('approve', 'request_changes', 'comment')),
    comment_id    uuid REFERENCES conv_comments (id) ON DELETE SET NULL,
    token_id      uuid,
    limited       boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now(),
    closed_at     timestamptz,
    closed_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    closed_reason text NOT NULL DEFAULT '',
    related       boolean NOT NULL DEFAULT false
);
CREATE INDEX proposal_verdicts_proposal ON proposal_verdicts (proposal_id, reviewer_id, created_at DESC);
CREATE INDEX proposal_verdicts_project ON proposal_verdicts (project_id, reviewer_id);
CREATE INDEX proposal_verdicts_comment ON proposal_verdicts (comment_id) WHERE comment_id IS NOT NULL;
SELECT jighub_rls_aplicar('proposal_verdicts', 'project_id', 'projects', 'estricta');

ALTER TABLE proposal_settings
    ADD COLUMN review_required boolean NOT NULL DEFAULT false,
    ADD COLUMN review_dismiss_on_push boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposal_settings DROP COLUMN review_required, DROP COLUMN review_dismiss_on_push;
SELECT jighub_rls_quitar('proposal_verdicts');
DROP TABLE proposal_verdicts;
