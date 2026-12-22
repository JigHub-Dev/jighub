-- +goose Up
-- Entornos y despliegues (docs/diseno/despliegues.md): jighub no ejecuta nada; apunta qué @N hay en cada sitio y quién lo
-- puso, autoriza y avisa. Todo se añade: la versión anterior sigue funcionando.

-- Un entorno no se borra: se quita (removed_at) y su historial se queda. needs_approval y people_only hacen de él un entorno
-- protegido; sin ninguno de los dos despliega quien puede entrar cambios.
CREATE TABLE environments (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name           text NOT NULL CHECK (name ~ '^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$'),
    url            text NOT NULL DEFAULT '' CHECK (char_length(url) <= 500),
    position       integer NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 999),
    people_only    boolean NOT NULL DEFAULT false,
    needs_approval boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    removed_at     timestamptz
);
CREATE UNIQUE INDEX environments_name_idx ON environments (project_id, name) WHERE removed_at IS NULL;

CREATE TABLE environment_deployers (
    environment_id uuid NOT NULL REFERENCES environments (id) ON DELETE CASCADE,
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (environment_id, user_id)
);

-- Lo apuntado no se edita: después del alta solo avanzan el estado y sus horas, y se rellenan una vez el registro y la nota
-- del cierre. responsible_ids son las cuentas que no pueden dar el visto bueno, fijadas al pedirlo.
CREATE TABLE deployments (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    environment_id  uuid NOT NULL REFERENCES environments (id) ON DELETE CASCADE,
    tx              bigint NOT NULL CHECK (tx > 0),
    state           text NOT NULL CHECK (state IN ('pedido', 'autorizado', 'en_curso', 'correcto', 'fallido', 'rechazado', 'cancelado')),
    rollback        boolean NOT NULL DEFAULT false,
    log_url         text NOT NULL DEFAULT '' CHECK (char_length(log_url) <= 500),
    note            text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    outcome_note    text NOT NULL DEFAULT '' CHECK (char_length(outcome_note) <= 500),
    requested_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    requested_by    text NOT NULL DEFAULT '',
    requested_agent boolean NOT NULL DEFAULT false,
    token_name      text NOT NULL DEFAULT '',
    responsible_ids uuid[] NOT NULL DEFAULT '{}',
    decided_by_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_by      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    decided_at      timestamptz,
    started_at      timestamptz,
    finished_at     timestamptz
);
CREATE INDEX deployments_project_idx ON deployments (project_id, created_at DESC, id DESC);
CREATE INDEX deployments_env_idx ON deployments (environment_id, created_at DESC, id DESC);
CREATE INDEX deployments_current_idx ON deployments (environment_id, finished_at DESC) WHERE state = 'correcto';

CREATE TABLE deployment_events (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    deployment_id uuid NOT NULL REFERENCES deployments (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    state         text NOT NULL,
    actor_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    actor         text NOT NULL DEFAULT '',
    token_name    text NOT NULL DEFAULT '',
    note          text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX deployment_events_idx ON deployment_events (deployment_id, id);

SELECT jighub_rls_aplicar('environments', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('environment_deployers', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('deployments', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('deployment_events', 'project_id', 'projects', 'estricta');

-- Una política de CI puede dar además project.deploy (internal/citrust, Grantable).
-- jighub:compatible: la versión anterior escribe políticas que la regla nueva sigue admitiendo
ALTER TABLE trust_policies DROP CONSTRAINT trust_policies_permissions_known;
-- jighub:compatible: la lista nueva contiene la anterior entera y la tabla es pequeña
ALTER TABLE trust_policies ADD CONSTRAINT trust_policies_permissions_known CHECK (
    cardinality(permissions) BETWEEN 1 AND 6
    AND permissions <@ ARRAY['project.read', 'project.comment', 'project.propose', 'project.land', 'project.checks', 'project.deploy']::text[]);

-- En una fila desligada tampoco se guardan los eventos de despliegues, que apuntan @N de ese proyecto (`jigEvents`,
-- internal/accounts/identidad.go). Disparador aparte, como el de las claves: no toca las listas de las demás migraciones.
-- jighub:compatible: la versión anterior no escribe eventos de estas clases.
CREATE TRIGGER b_solo_enlazada_despliegues BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind IN ('despliegue', 'deployment'))
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose Down
DROP TRIGGER b_solo_enlazada_despliegues ON events;
ALTER TABLE trust_policies DROP CONSTRAINT trust_policies_permissions_known;
-- NOT VALID: las políticas que ya den project.deploy se quedan como están.
ALTER TABLE trust_policies ADD CONSTRAINT trust_policies_permissions_known CHECK (
    cardinality(permissions) BETWEEN 1 AND 5
    AND permissions <@ ARRAY['project.read', 'project.comment', 'project.propose', 'project.land', 'project.checks']::text[]) NOT VALID;
DROP TABLE deployment_events;
DROP TABLE deployments;
DROP TABLE environment_deployers;
DROP TABLE environments;
-- +goose StatementBegin
DROP FUNCTION IF EXISTS jighub_org_de_environments(), jighub_org_de_environment_deployers(), jighub_org_de_deployments(), jighub_org_de_deployment_events();
-- +goose StatementEnd
