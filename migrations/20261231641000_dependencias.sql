-- +goose Up
-- Dependencias de cada proyecto (docs/diseno/DEPENDENCIAS.md): lo leído de sus archivos de bloqueo y los avisos de fallos
-- conocidos. Solo tablas nuevas: la versión anterior no las conoce. Todo menos los descartes se puede borrar y recalcular.

-- Hasta dónde se calculó cada proyecto y con qué base de fallos (osv_sync es la marca de sus descargas; vacío, sin base).
CREATE TABLE deps_state (
    project_id  uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    tx          bigint      NOT NULL DEFAULT 0,
    osv_sync    text        NOT NULL DEFAULT '',
    computed_at timestamptz NOT NULL DEFAULT now(),
    omitted     integer     NOT NULL DEFAULT 0, -- archivos de bloqueo que no se leyeron por el tope
    alerts_omitted integer  NOT NULL DEFAULT 0, -- fallos menos graves que no caben en el tope de avisos
    tried_at    timestamptz -- el último intento, también si falló: el repaso no vuelve siempre al mismo
);
SELECT jighub_rls_aplicar('deps_state', 'project_id', 'projects', 'estricta');

-- Un archivo de bloqueo vigente. tx es el último @N que lo cambió.
CREATE TABLE deps_file (
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text    NOT NULL,
    ecosystem  text    NOT NULL DEFAULT '',
    tx         bigint  NOT NULL,
    packages   integer NOT NULL DEFAULT 0,
    edges      integer NOT NULL DEFAULT 0, -- relaciones «requiere» guardadas
    truncated  boolean NOT NULL DEFAULT false,
    error      text    NOT NULL DEFAULT '', -- por qué no se pudo leer
    knows_direct boolean NOT NULL DEFAULT false, -- el formato dice qué es directo: un «no» vale
    knows_dev    boolean NOT NULL DEFAULT false, -- y qué es de desarrollo
    PRIMARY KEY (project_id, path)
);
SELECT jighub_rls_aplicar('deps_file', 'project_id', 'projects', 'estricta');

-- since_tx: el primer @N en que se vio esa versión en ese archivo sin interrupción.
CREATE TABLE deps_package (
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text    NOT NULL,
    ecosystem  text    NOT NULL,
    name       text    NOT NULL,
    version    text    NOT NULL,
    direct     boolean NOT NULL,
    dev        boolean NOT NULL,
    requires   text[]  NOT NULL DEFAULT '{}', -- «nombre@versión»
    since_tx   bigint  NOT NULL,
    PRIMARY KEY (project_id, path, ecosystem, name, version),
    FOREIGN KEY (project_id, path) REFERENCES deps_file (project_id, path) ON DELETE CASCADE
);
CREATE INDEX deps_package_name ON deps_package (project_id, ecosystem, name, version);
SELECT jighub_rls_aplicar('deps_package', 'project_id', 'projects', 'estricta');

-- Un fallo conocido en una versión que el proyecto usa (o usó: resolved_at). El descarte se conserva aunque se cierre.
CREATE TABLE deps_alert (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    ecosystem      text        NOT NULL,
    name           text        NOT NULL,
    version        text        NOT NULL,
    vuln_id        text        NOT NULL,
    aliases        text[]      NOT NULL DEFAULT '{}',
    summary        text        NOT NULL DEFAULT '',
    severity       text        NOT NULL DEFAULT '' CHECK (severity IN ('critical', 'high', 'medium', 'low', '')),
    fixed_in       text        NOT NULL DEFAULT '',
    url            text        NOT NULL DEFAULT '',
    first_tx       bigint      NOT NULL,
    first_seen_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at    timestamptz,
    dismissed_at   timestamptz,
    dismissed_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    dismiss_reason text        NOT NULL DEFAULT '',
    notified_at    timestamptz,
    UNIQUE (project_id, ecosystem, name, version, vuln_id),
    CONSTRAINT deps_alert_motivo CHECK (dismissed_at IS NULL OR dismiss_reason <> '')
);
SELECT jighub_rls_aplicar('deps_alert', 'project_id', 'projects', 'estricta');

-- Todo esto es leído de jig: sigue las guardas de 20261231452500. Una fila desligada no lo guarda ni lo conserva.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON deps_state FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON deps_file FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON deps_package FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON deps_alert FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- Corre con el rol y el contexto de quien actualiza la fila, como jighub_enlace_decidido. deps_package cae con deps_file.
-- +goose StatementBegin
CREATE FUNCTION jighub_deps_desligada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Los avisos llevan motivos escritos por personas: solo se van si la fila deja (o vuelve a tomar) otro nombre de jig. Salir
    -- de la duda con «es el mismo proyecto» rehace las cachés y los conserva.
    IF OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name THEN
        DELETE FROM deps_alert WHERE project_id = NEW.id;
    END IF;
    DELETE FROM deps_file WHERE project_id = NEW.id;
    DELETE FROM deps_state WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: la versión anterior desliga y enlaza igual; solo se borran además tablas que ella no conoce.
CREATE TRIGGER jighub_deps_desligada AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name OR (OLD.jigd_doubt_ms IS NOT NULL AND NEW.jigd_doubt_ms IS NULL))
    EXECUTE FUNCTION jighub_deps_desligada();

-- Los eventos «dependencia» también salen de jig: la guarda de events pasa a conocerlos.
-- jighub:compatible: la versión anterior no escribe esa clase; las demás quedan como estaban.
DROP TRIGGER b_solo_enlazada ON events;
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind IN ('land', 'incidente', 'incidente-cerrado', 'reversion', 'reparacion', 'reparo', 'parado', 'atascado', 'aprobacion',
        'decision', 'resumen-tarea', 'verify.green', 'verify.red', 'dependencia'))
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose Down
DROP TRIGGER b_solo_enlazada ON events;
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind IN ('land', 'incidente', 'incidente-cerrado', 'reversion', 'reparacion', 'reparo', 'parado', 'atascado', 'aprobacion',
        'decision', 'resumen-tarea', 'verify.green', 'verify.red'))
    EXECUTE FUNCTION jighub_solo_enlazada();
DROP TRIGGER jighub_deps_desligada ON projects;
DROP FUNCTION jighub_deps_desligada();
SELECT jighub_rls_quitar('deps_alert');
DROP TABLE deps_alert;
SELECT jighub_rls_quitar('deps_package');
DROP TABLE deps_package;
SELECT jighub_rls_quitar('deps_file');
DROP TABLE deps_file;
SELECT jighub_rls_quitar('deps_state');
DROP TABLE deps_state;
