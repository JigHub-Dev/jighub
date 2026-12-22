-- +goose Up
-- Tope de espacio por dueño (internal/espacio, docs/CUENTAS-Y-PERMISOS.md «Espacio por dueño»).
--
-- El `limit_storage_mb` del plan gratis se queda como está: en los planes base el tope lo pone la instalación
-- (JIGHUB_OWNER_STORAGE_MB, quota.LimitOf) y ese campo no se lee; una versión anterior a la que se vuelva encuentra el suyo.

-- Lo último que se midió de cada proyecto y el tope que jighub le puso en jig (0: ninguno). `tip` y `changed_at` sirven para dar
-- más parte del hueco a los proyectos que se están tocando.
CREATE TABLE project_storage (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL,
    bytes       bigint NOT NULL DEFAULT 0,
    quota_bytes bigint NOT NULL DEFAULT 0,
    tip         bigint NOT NULL DEFAULT 0,
    changed_at  timestamptz,
    measured_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_storage', 'project_id', 'projects', 'estricta');

-- Hasta dónde se avisó a cada dueño (80 o 95 %) y si ya salió el correo. El dueño es una persona o una organización, así que la
-- tabla es global y solo la lee internal/espacio.
CREATE TABLE storage_alerts (
    owner_kind text NOT NULL CHECK (owner_kind IN ('persona', 'org')),
    owner_id   uuid NOT NULL,
    level      integer NOT NULL,
    mailed     boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_kind, owner_id)
);

-- El tope que la administración le pone a una persona concreta, por encima del de la instalación.
CREATE TABLE storage_grants (
    user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    limit_mb   integer NOT NULL CHECK (limit_mb > 0),
    set_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Sitio apartado por una importación que jig aún está escribiendo: dos a la vez no se quedan con el mismo hueco. Vence solo.
CREATE TABLE storage_holds (
    import_id  uuid PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    bytes      bigint NOT NULL,
    expires_at timestamptz NOT NULL
);
SELECT jighub_rls_aplicar('storage_holds', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('storage_holds');
DROP TABLE storage_holds;
DROP TABLE storage_grants;
DROP TABLE storage_alerts;
SELECT jighub_rls_quitar('project_storage');
DROP TABLE project_storage;
