-- +goose Up
-- Propuestas, troncos, marcadores y versiones. Es la capa de jighub sobre lo que jig todavía no tiene (P1 troncos, P2 marcadores
-- personalizados, P3 propuestas): cada tabla dice qué operación de jig la reemplazará (docs/PROPUESTAS-TRONCOS-VERSIONES.md).

-- ---------- Troncos (P1) ----------
-- jig hoy tiene un solo tronco por proyecto, `principal`, que no vive aquí: se deriva de jigd. Esta tabla guarda los demás
-- (cuando jig los cree se sincronizan con `jig_synced`) y los datos propios de jighub de cualquiera: propósito, dueño, cierre.
CREATE TABLE trunks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name          text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._/-]{0,63}$' AND name !~ '^[0-9]+$'),
    purpose       text NOT NULL DEFAULT '' CHECK (char_length(purpose) <= 300),
    state         text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed')),
    -- Nacimiento: el tronco y el @N desde donde nació (P1: registro `Origin`).
    origin_trunk  text NOT NULL DEFAULT 'principal',
    origin_tx     bigint NOT NULL DEFAULT 0,
    -- Dueño: quien lo creó (persona o agente) y, si es un agente, su responsable (a quien se le cuenta el cupo).
    owner_kind    text NOT NULL DEFAULT 'user' CHECK (owner_kind IN ('user', 'agent', 'system')),
    owner_id      uuid,
    owner_name    text NOT NULL DEFAULT '',
    responsible_id uuid,
    -- Cierre automático por inactividad, en días; NULL = nunca. `keep` lo protege siempre (como `principal`).
    idle_close_days integer CHECK (idle_close_days IS NULL OR idle_close_days BETWEEN 1 AND 365),
    keep          boolean NOT NULL DEFAULT false,
    -- Propuesta que lo originó, si es un tronco corto de propuesta.
    proposal_number integer,
    -- Cierre: injertado en otro tronco o cerrado a secas.
    close_reason  text CHECK (close_reason IN ('grafted', 'idle', 'manual', 'proposal_closed')),
    grafted_to    text,
    grafted_tx    bigint,
    closed_by     text,
    closed_at     timestamptz,
    last_land_at  timestamptz NOT NULL DEFAULT now(),
    -- jig ya conoce este tronco (cuando P1 exista); mientras no, es solo un modelo en jighub.
    jig_synced    boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX trunks_project_name_key ON trunks (project_id, name);
CREATE INDEX trunks_open_idx ON trunks (project_id) WHERE state = 'open';

-- Cupos y plazo por proyecto (`[trunks]` de P1: máximo de troncos abiertos, cupo por responsable y cierre por inactividad).
CREATE TABLE trunk_settings (
    project_id      uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    max_open        integer NOT NULL DEFAULT 8 CHECK (max_open BETWEEN 1 AND 64),
    per_owner       integer NOT NULL DEFAULT 2 CHECK (per_owner BETWEEN 1 AND 64),
    default_idle_days integer NOT NULL DEFAULT 14 CHECK (default_idle_days BETWEEN 1 AND 365),
    -- Propósito del tronco `principal` (el único que existe en jig hoy).
    principal_purpose text NOT NULL DEFAULT '' CHECK (char_length(principal_purpose) <= 300),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Injertos: un cambio (o una propuesta) reaplicado como land en otro tronco, con enlace a su origen (P1 §5.4). Los enlaces se
-- muestran en ambos troncos. `from_tx` es 0 cuando el origen es una propuesta (`from_proposal`).
CREATE TABLE trunk_grafts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    from_trunk     text NOT NULL,
    from_tx        bigint NOT NULL DEFAULT 0,
    from_proposal  integer,
    to_trunk       text NOT NULL DEFAULT 'principal',
    to_tx          bigint NOT NULL,
    -- true si el resultado es exactamente el cambio del origen (sin ediciones al resolver).
    exact          boolean NOT NULL DEFAULT true,
    squash         boolean NOT NULL DEFAULT true,
    by_name        text NOT NULL,
    note           text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX trunk_grafts_to_key ON trunk_grafts (project_id, to_trunk, to_tx, from_trunk, from_tx, COALESCE(from_proposal, 0));
CREATE INDEX trunk_grafts_from_idx ON trunk_grafts (project_id, from_trunk, from_tx);

-- ---------- Marcadores (P2) ----------
-- Los de jig (`@verde`, `@verde-completo`) salen del verificador y los personalizados de P2 de la operación `markers`; ninguno
-- se guarda aquí. Esta tabla guarda solo los marcadores FIJOS que jighub crea mientras jig no tiene P2 (los de las versiones):
-- cuando jig los tenga, `jig_synced` pasa a true tras crearlos allí y la tabla queda como respaldo de la historia.
CREATE TABLE markers (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trunk       text NOT NULL DEFAULT 'principal',
    name        text NOT NULL CHECK (name ~ '^[a-z][a-z0-9._-]{0,63}$' AND name NOT IN ('verde', 'verde-completo', 'punta')),
    kind        text NOT NULL DEFAULT 'fixed' CHECK (kind IN ('fixed', 'moving')),
    tx          bigint NOT NULL CHECK (tx >= 1),
    reason      text NOT NULL DEFAULT '',
    created_by  text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    jig_synced  boolean NOT NULL DEFAULT false,
    -- Un fijo borrado deja el nombre ocupado para siempre (P2 §3.1): no se borra la fila, se marca.
    deleted_at  timestamptz
);
CREATE UNIQUE INDEX markers_name_key ON markers (project_id, trunk, lower(name));
CREATE INDEX markers_tx_idx ON markers (project_id, tx);

-- ---------- Versiones ----------
-- Una versión es un marcador fijo más notas de jighub (las `releases` de GitHub). El marcador es el `tag`.
CREATE TABLE releases (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trunk         text NOT NULL DEFAULT 'principal',
    tag           text NOT NULL CHECK (tag ~ '^[a-z][a-z0-9._-]{0,63}$'),
    tx            bigint NOT NULL CHECK (tx >= 1),
    -- Versión anterior contra la que se agrupan los cambios incluidos (0 = desde el principio).
    prev_tag      text NOT NULL DEFAULT '',
    prev_tx       bigint NOT NULL DEFAULT 0,
    title         text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    -- Texto de las notas escrito por una persona (markdown) y resumen generado de los cambios (JSON, congelado al publicar).
    notes_md      text NOT NULL DEFAULT '' CHECK (char_length(notes_md) <= 100000),
    summary       jsonb NOT NULL DEFAULT '{}',
    state         text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'published')),
    prerelease    boolean NOT NULL DEFAULT false,
    created_by    text NOT NULL,
    created_by_id uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    published_at  timestamptz
);
CREATE UNIQUE INDEX releases_tag_key ON releases (project_id, lower(tag));
CREATE INDEX releases_pub_idx ON releases (project_id, published_at DESC) WHERE state = 'published';

-- Archivos descargables de una versión: `export` de su @N empaquetado, con su suma SHA-256.
CREATE TABLE release_assets (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    release_id  uuid NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    format      text NOT NULL CHECK (format IN ('tar.gz', 'zip')),
    name        text NOT NULL,
    state       text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'ready', 'failed')),
    size        bigint NOT NULL DEFAULT 0,
    sha256      text NOT NULL DEFAULT '',
    storage_key text NOT NULL DEFAULT '',
    error       text NOT NULL DEFAULT '',
    built_at    timestamptz,
    UNIQUE (release_id, format)
);

-- ---------- Propuestas (P3) ----------
-- Un cambio de alguien sin permiso de land, que espera revisión antes de entrar. Hoy se guarda aquí como un conjunto de cambios de
-- archivos contra `base_tx`; cuando jig tenga troncos cortos (P1) y autoría delegada (P3.1), una propuesta es un tronco corto
-- `propuesta/<n>` y unir es injertarlo con `act_as`.
CREATE TABLE proposals (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number           integer NOT NULL,
    title            text NOT NULL CHECK (title = btrim(title) AND char_length(title) BETWEEN 1 AND 200),
    state            text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'merged', 'closed')),
    trunk            text NOT NULL DEFAULT 'principal',
    -- Versión actual (se rehace contra la punta nueva sin cambiar de propuesta) y su base.
    rev              integer NOT NULL DEFAULT 1,
    base_tx          bigint NOT NULL,
    -- Autor: cuenta de jighub (persona o agente). Un agente cuelga de su responsable.
    author_kind      text NOT NULL CHECK (author_kind IN ('user', 'agent')),
    author_id        uuid REFERENCES users (id) ON DELETE SET NULL,
    author_name      text NOT NULL,
    author_display   text NOT NULL DEFAULT '',
    responsible_id   uuid,
    -- Entre proyectos: el proyecto de origen (un derivado) y el rango de @N de donde salió el cambio.
    source_project_id uuid REFERENCES projects (id) ON DELETE SET NULL,
    source_from_tx   bigint,
    source_to_tx     bigint,
    -- Unión: el land en que entró y quién lo unió. `authorship` dice cómo quedó la autoría en jig.
    merged_tx        bigint,
    merged_by_id     uuid,
    merged_by_name   text,
    merged_at        timestamptz,
    authorship       text CHECK (authorship IN ('pending_jig', 'delegated')),
    closed_by        text,
    close_reason     text CHECK (close_reason IN ('manual', 'author', 'superseded', 'stale')),
    closed_at        timestamptz,
    -- Acuerdo para correr pruebas sobre código de alguien nuevo (COMUNIDAD §3); null = sin pedir.
    checks_approved_by text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX proposals_number_key ON proposals (project_id, number);
CREATE INDEX proposals_state_idx ON proposals (project_id, state, updated_at DESC);
CREATE INDEX proposals_author_idx ON proposals (author_id, state);

CREATE TABLE proposal_revisions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id uuid NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    rev         integer NOT NULL,
    base_tx     bigint NOT NULL,
    note        text NOT NULL DEFAULT '',
    by_name     text NOT NULL,
    files       integer NOT NULL DEFAULT 0,
    added       integer NOT NULL DEFAULT 0,
    removed     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (proposal_id, rev)
);

-- Un archivo de una versión de la propuesta. `new_content` es el archivo entero como quedaría (NULL si se borra o es binario sin
-- guardar); `base_hash` es el SHA-256 del archivo en la base (vacío si es nuevo): con él se sabe si el tronco lo tocó desde entonces.
CREATE TABLE proposal_changes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    revision_id uuid NOT NULL REFERENCES proposal_revisions (id) ON DELETE CASCADE,
    position    integer NOT NULL,
    path        text NOT NULL,
    old_path    text NOT NULL DEFAULT '',
    op          text NOT NULL CHECK (op IN ('add', 'modify', 'delete', 'rename')),
    executable  boolean NOT NULL DEFAULT false,
    base_hash   text NOT NULL DEFAULT '',
    new_hash    text NOT NULL DEFAULT '',
    new_content bytea,
    is_binary   boolean NOT NULL DEFAULT false,
    diff        text NOT NULL DEFAULT '',
    added       integer NOT NULL DEFAULT 0,
    removed     integer NOT NULL DEFAULT 0,
    UNIQUE (revision_id, path)
);

-- Comprobaciones de una versión de la propuesta: lo que jighub verifica hoy (aplica limpio, zonas, tamaño) y, cuando jig tenga
-- troncos cortos, el verde del tronco de la propuesta.
CREATE TABLE proposal_checks (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id uuid NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    rev         integer NOT NULL,
    name        text NOT NULL,
    state       text NOT NULL CHECK (state IN ('ok', 'fail', 'pending', 'info')),
    detail      text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (proposal_id, rev, name)
);

-- +goose Down
DROP TABLE IF EXISTS proposal_checks, proposal_changes, proposal_revisions, proposals, release_assets, releases, markers, trunk_grafts, trunk_settings, trunks;
