-- +goose Up
-- Las notas largas de los cambios, para buscar en ellas (internal/index/notas.go, docs/diseno/BUSCAR-CAMBIOS.md). Solo se añade.
-- '' es un cambio ya mirado del que no se guarda nada. Se borran con su fila del índice del tronco.
CREATE TABLE trunk_notes (
    project_id uuid   NOT NULL,
    tx         bigint NOT NULL,
    notes      text   NOT NULL,
    PRIMARY KEY (project_id, tx),
    FOREIGN KEY (project_id, tx) REFERENCES trunk_index (project_id, tx) ON DELETE CASCADE
);
SELECT jighub_rls_aplicar('trunk_notes', 'project_id', 'projects', 'estricta');
-- jighub:compatible: índice parcial de una tabla que se rehace; se construye en una instalación sin apenas cambios.
CREATE INDEX trunk_index_has_notes ON trunk_index (project_id, tx) WHERE has_notes;

-- +goose Down
DROP INDEX trunk_index_has_notes;
DROP TABLE trunk_notes;
