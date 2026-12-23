-- +goose Up
-- jighub:compatible: tabla nueva y vacía; una versión anterior no la lee ni la escribe.
-- Trasladar una discusión a otro proyecto de la misma organización (internal/issues/traslado_discusion.go). Como en los
-- issues (issue_transfers), el original queda donde estaba, sin su contenido, y esta fila lleva su dirección a la nueva.
CREATE TABLE discussion_transfers (
    from_project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    from_number     integer NOT NULL,
    to_project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    to_number       integer NOT NULL,
    transferred_by  text NOT NULL,
    transferred_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (from_project_id, from_number),
    CONSTRAINT discussion_transfers_distinct CHECK (from_project_id <> to_project_id)
);
CREATE UNIQUE INDEX discussion_transfers_to_key ON discussion_transfers (to_project_id, to_number);
SELECT jighub_rls_aplicar('discussion_transfers', 'from_project_id', 'projects', 'estricta');

-- +goose Down
-- jighub:corte: volver atrás pierde adónde se fue cada discusión trasladada.
SELECT jighub_rls_quitar('discussion_transfers');
DROP TABLE discussion_transfers;
