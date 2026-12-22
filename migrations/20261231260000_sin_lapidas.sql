-- jig @150 ya borra proyectos (`project_delete`): no hace falta recordar los borrados para que la sincronización no los registre.
-- +goose Up
DROP TABLE project_tombstones;

-- +goose Down
CREATE TABLE project_tombstones (
    jigd_project text PRIMARY KEY,
    org_id       uuid REFERENCES organizations(id) ON DELETE SET NULL,
    slug         text NOT NULL,
    deleted_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    deleted_at   timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_tombstones', NULL, NULL, 'anulable');
