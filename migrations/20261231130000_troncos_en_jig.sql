-- +goose Up
-- Los troncos (P1) ya viven en jig: nombre, propósito, origen, estado, quién lo creó, `keep`, cierre, motivo, dónde se injertó,
-- punta, verde y distancia salen de `trunks` y los injertos de `graft` (se leen de jig, no se copian). jighub solo guarda lo que
-- jig no sabe: quién (persona o agente) y su responsable dueño de cada tronco que se creó desde jighub, para el cupo por
-- responsable (P12 de jig, todavía sin hacer), y los dos ajustes propios de la página de troncos.
CREATE TABLE trunk_owners (
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name           text NOT NULL,
    owner_kind     text NOT NULL DEFAULT 'user' CHECK (owner_kind IN ('user', 'agent', 'system')),
    owner_id       uuid,
    owner_name     text NOT NULL DEFAULT '',
    responsible_id uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, name)
);
CREATE INDEX trunk_owners_responsible_idx ON trunk_owners (project_id, responsible_id) WHERE responsible_id IS NOT NULL;
-- Aislamiento por organización (docs/CUENTAS-Y-PERMISOS.md «Tabla nueva»): por eso esta migración va después de 20261231000100.
SELECT jighub_rls_aplicar('trunk_owners', 'project_id', 'projects', 'estricta');

-- Lo que había en `trunks` con dueño conocido pasa a `trunk_owners` (si jig no conoce ese tronco, la fila queda sin uso).
INSERT INTO trunk_owners (project_id, name, owner_kind, owner_id, owner_name, responsible_id, created_at)
SELECT project_id, name, owner_kind, owner_id, owner_name, responsible_id, created_at FROM trunks WHERE owner_kind <> 'system'
ON CONFLICT DO NOTHING;

SELECT jighub_rls_quitar('trunk_grafts');
SELECT jighub_rls_quitar('trunks');
DROP TABLE trunk_grafts;
DROP TABLE trunks;

-- El máximo de troncos abiertos y el cierre por inactividad son de jig (`[trunks] max` e `idle_close` en jig.toml).
ALTER TABLE trunk_settings DROP COLUMN max_open, DROP COLUMN default_idle_days;

-- +goose Down
ALTER TABLE trunk_settings
    ADD COLUMN max_open integer NOT NULL DEFAULT 8 CHECK (max_open BETWEEN 1 AND 64),
    ADD COLUMN default_idle_days integer NOT NULL DEFAULT 14 CHECK (default_idle_days BETWEEN 1 AND 365);

CREATE TABLE trunks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name          text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._/-]{0,63}$' AND name !~ '^[0-9]+$'),
    purpose       text NOT NULL DEFAULT '' CHECK (char_length(purpose) <= 300),
    state         text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed')),
    origin_trunk  text NOT NULL DEFAULT 'principal',
    origin_tx     bigint NOT NULL DEFAULT 0,
    owner_kind    text NOT NULL DEFAULT 'user' CHECK (owner_kind IN ('user', 'agent', 'system')),
    owner_id      uuid,
    owner_name    text NOT NULL DEFAULT '',
    responsible_id uuid,
    idle_close_days integer CHECK (idle_close_days IS NULL OR idle_close_days BETWEEN 1 AND 365),
    keep          boolean NOT NULL DEFAULT false,
    proposal_number integer,
    close_reason  text CHECK (close_reason IN ('grafted', 'idle', 'manual', 'proposal_closed')),
    grafted_to    text,
    grafted_tx    bigint,
    closed_by     text,
    closed_at     timestamptz,
    last_land_at  timestamptz NOT NULL DEFAULT now(),
    jig_synced    boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX trunks_project_name_key ON trunks (project_id, name);
CREATE INDEX trunks_open_idx ON trunks (project_id) WHERE state = 'open';

CREATE TABLE trunk_grafts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    from_trunk     text NOT NULL,
    from_tx        bigint NOT NULL DEFAULT 0,
    from_proposal  integer,
    to_trunk       text NOT NULL DEFAULT 'principal',
    to_tx          bigint NOT NULL,
    exact          boolean NOT NULL DEFAULT true,
    squash         boolean NOT NULL DEFAULT true,
    by_name        text NOT NULL,
    note           text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX trunk_grafts_to_key ON trunk_grafts (project_id, to_trunk, to_tx, from_trunk, from_tx, COALESCE(from_proposal, 0));
CREATE INDEX trunk_grafts_from_idx ON trunk_grafts (project_id, from_trunk, from_tx);

-- Con RLS otra vez, como las dejó 20261231000000 (su Down las espera así).
SELECT jighub_rls_aplicar('trunks', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunk_grafts', 'project_id', 'projects', 'estricta');

INSERT INTO trunks (project_id, name, owner_kind, owner_id, owner_name, responsible_id, created_at)
SELECT project_id, name, owner_kind, owner_id, owner_name, responsible_id, created_at FROM trunk_owners
ON CONFLICT DO NOTHING;

SELECT jighub_rls_quitar('trunk_owners');
DROP TABLE trunk_owners;
