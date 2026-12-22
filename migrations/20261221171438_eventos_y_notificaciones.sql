-- +goose Up
-- Eventos del tronco y notificaciones por excepción (docs/diseno/COMUNIDAD.md §8).
--
-- `events` es el registro de hechos que jighub observa en jig (un land, un incidente, una reversión, una aprobación
-- pendiente, una nota con reparos) o que ocurren en jighub (una mención). Su `id` es el cursor de la capa en vivo: el día que
-- jig entregue eventos con cursor (P4.1) y la web pase a SSE, `Last-Event-ID` será este número. `dedupe_key` hace que
-- observar dos veces lo mismo (reinicio, dos réplicas) no cree dos eventos.
--
-- `notifications` es lo que espera a una persona. Es la fuente de la bandeja «Para mirar».

CREATE TABLE events (
    id         bigserial PRIMARY KEY,
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    kind       text NOT NULL,
    tx         bigint,
    actor      text NOT NULL DEFAULT '',
    task       text NOT NULL DEFAULT '',
    subject    text NOT NULL DEFAULT '',
    title      text NOT NULL,
    body       text NOT NULL DEFAULT '',
    data       jsonb NOT NULL DEFAULT '{}',
    dedupe_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX events_dedupe_key ON events (dedupe_key);
CREATE INDEX events_project_idx ON events (project_id, id);
CREATE INDEX events_kind_idx ON events (project_id, kind, id DESC);

CREATE TABLE notifications (
    id         bigserial PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    event_id   bigint REFERENCES events (id) ON DELETE SET NULL,
    kind       text NOT NULL,
    urgency    text NOT NULL CHECK (urgency IN ('inmediata', 'resumen')),
    -- Para los resúmenes (lands de agentes por tarea): una sola fila abierta por (persona, grupo) que va acumulando.
    group_key  text NOT NULL DEFAULT '',
    subject    text NOT NULL DEFAULT '',
    title      text NOT NULL,
    body       text NOT NULL DEFAULT '',
    href       text NOT NULL DEFAULT '',
    tx         bigint,
    count      integer NOT NULL DEFAULT 1,
    detail     jsonb NOT NULL DEFAULT '{}',
    state      text NOT NULL DEFAULT 'nueva' CHECK (state IN ('nueva', 'vista', 'hecha')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    seen_at    timestamptz,
    done_at    timestamptz,
    emailed_at timestamptz
);
CREATE INDEX notifications_user_open_idx ON notifications (user_id, state, updated_at DESC);
CREATE UNIQUE INDEX notifications_group_open_key ON notifications (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha';
CREATE INDEX notifications_email_idx ON notifications (urgency, emailed_at) WHERE emailed_at IS NULL AND state <> 'hecha';

-- Preferencias de avisos de cada persona. El correo se configura por entorno (JIGHUB_SMTP_*); aquí solo va a dónde y cuánto.
CREATE TABLE notification_prefs (
    user_id         uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    email           text NOT NULL DEFAULT '',
    email_immediate boolean NOT NULL DEFAULT true,
    digest          text NOT NULL DEFAULT 'dia' CHECK (digest IN ('nunca', 'hora', 'dia')),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Suscripción a un proyecto: `excepciones` (lo decidido en COMUNIDAD §8), `todo` (además, resumen por tarea de los lands
-- de agentes) o `silencio` (solo menciones).
CREATE TABLE project_subscriptions (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    level      text NOT NULL DEFAULT 'excepciones' CHECK (level IN ('excepciones', 'todo', 'silencio')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id)
);

-- Un agente silenciado no genera avisos para esa persona.
CREATE TABLE muted_agents (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    agent   text NOT NULL,
    PRIMARY KEY (user_id, agent)
);

-- Quien se hace cargo de un incidente abierto (los «incidentes sin dueño» van a Para mirar hasta que alguien lo toma).
CREATE TABLE incident_owners (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    incident_id bigint NOT NULL,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    claimed_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, incident_id)
);

-- Corridas del verificador observadas por jighub (jig solo guarda la última): da la historia de corridas de la pantalla
-- Verificación. Reconstruible hacia delante, no hacia atrás.
CREATE TABLE verify_runs (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    run_ms      bigint NOT NULL,
    ok          boolean NOT NULL,
    scope       text NOT NULL,
    tip         bigint NOT NULL,
    duration_ms bigint NOT NULL,
    PRIMARY KEY (project_id, run_ms)
);

-- +goose Down
DROP TABLE verify_runs;
DROP TABLE incident_owners;
DROP TABLE muted_agents;
DROP TABLE project_subscriptions;
DROP TABLE notification_prefs;
DROP TABLE notifications;
DROP TABLE events;
