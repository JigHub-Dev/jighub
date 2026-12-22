-- +goose Up
-- jig guarda un tiempo una copia de lo borrado y no sabe de quién era: jighub anota antes de borrar quién la pagará y, cuando
-- jig contesta, cuánto ocupa y cuándo caduca (docs/CUENTAS-Y-PERMISOS.md, «Copias de proyectos borrados»).
-- `org_id` sin clave foránea a propósito: borrar la organización no perdona la copia.
CREATE TABLE deleted_backups (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(), -- con él se hace el `id` de la petición `project_delete`
    project_id   uuid NOT NULL UNIQUE,                       -- projects.id: otro si el nombre se vuelve a crear
    org_id       uuid NOT NULL,
    jigd_project text NOT NULL,
    owner_kind   text NOT NULL CHECK (owner_kind IN ('persona', 'org')),
    owner_id     uuid NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT now(),
    bytes        bigint CHECK (bytes >= 0),                  -- nulo: jig no ha confirmado la copia; no se cobra
    expires_ms   bigint,                                     -- con el nombre, dice cuál es en `usage.delete_backups`
    CHECK ((bytes IS NULL) = (expires_ms IS NULL))
);
CREATE INDEX deleted_backups_owner_idx ON deleted_backups (owner_kind, owner_id);
SELECT jighub_rls_aplicar('deleted_backups', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('deleted_backups');
DROP TABLE deleted_backups;
