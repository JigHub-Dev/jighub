-- +goose Up
-- Issues entre proyectos de la misma organización: cierre cruzado (`fixes otro#12` en un land de A cierra el #12 de B) y
-- transferencia de un issue a otro proyecto. Aditiva: nada se borra y las filas que había quedan igual de válidas.

-- El enlace con un land ya no es siempre del mismo proyecto. `project_id` sigue siendo el proyecto del LAND (donde está el tx y
-- de donde lo lee el vigilante); `issue_project_id` es el proyecto del ISSUE (igual que project_id en los de siempre).
ALTER TABLE issue_land_links ADD COLUMN issue_project_id uuid REFERENCES projects (id) ON DELETE CASCADE;
UPDATE issue_land_links SET issue_project_id = project_id;
ALTER TABLE issue_land_links ALTER COLUMN issue_project_id SET NOT NULL;
ALTER TABLE issue_land_links DROP CONSTRAINT issue_land_links_pkey;
ALTER TABLE issue_land_links ADD CONSTRAINT issue_land_links_pkey PRIMARY KEY (project_id, tx, issue_project_id, issue_number, rel);
CREATE INDEX issue_land_links_issue_idx ON issue_land_links (issue_project_id, issue_number);

-- Un issue cerrado por un land de otro proyecto guarda de cuál (NULL: del mismo). Sin esto, `closed_by_tx` sería ambiguo: el @5
-- de A y el @5 de B son lands distintos.
ALTER TABLE issues ADD COLUMN closed_by_project_id uuid REFERENCES projects (id) ON DELETE SET NULL;

-- Un issue transferido deja en el origen una fila: de ahí sale la redirección permanente de su URL vieja (y el aviso «transferido
-- a…» de su ficha). Cada issue se transfiere una sola vez; si el destino se vuelve a transferir, son dos filas encadenadas.
CREATE TABLE issue_transfers (
    from_project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    from_number     integer NOT NULL,
    to_project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    to_number       integer NOT NULL,
    transferred_by  text NOT NULL,
    transferred_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (from_project_id, from_number),
    CONSTRAINT issue_transfers_distinct CHECK (from_project_id <> to_project_id)
);
CREATE UNIQUE INDEX issue_transfers_to_key ON issue_transfers (to_project_id, to_number);

-- +goose Down
DROP TABLE issue_transfers;
ALTER TABLE issues DROP COLUMN closed_by_project_id;
DROP INDEX issue_land_links_issue_idx;
DELETE FROM issue_land_links WHERE issue_project_id <> project_id;
ALTER TABLE issue_land_links DROP CONSTRAINT issue_land_links_pkey;
ALTER TABLE issue_land_links ADD CONSTRAINT issue_land_links_pkey PRIMARY KEY (project_id, issue_number, tx, rel);
ALTER TABLE issue_land_links DROP COLUMN issue_project_id;
