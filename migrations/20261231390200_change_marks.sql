-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- Lo que jighub escribe en el tronco (unir una propuesta, aplicar una sugerencia, las copias de prueba) se apunta aquí antes de
-- pedírselo a jig: su mensaje no se analiza y solo cierra los issues de `closes`, los que confirmó quien unió. La marca viaja en el
-- motivo y vale para un solo @N.
CREATE TABLE change_marks (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    token      text NOT NULL,
    proposal   integer NOT NULL DEFAULT 0, -- la propuesta que se unía; 0: ninguna
    merger_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    closes     jsonb NOT NULL DEFAULT '[]',
    tx         bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, token)
);
CREATE INDEX change_marks_tx_idx ON change_marks (project_id, tx);
SELECT jighub_rls_aplicar('change_marks', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('change_marks');
DROP TABLE change_marks;
