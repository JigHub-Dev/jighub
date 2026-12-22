-- +goose Up
-- Claves filtradas (internal/claves, docs/diseno/CLAVES-FILTRADAS.md). Ninguna columna guarda el valor de una clave.

-- Los ajustes del proyecto. Sin fila: se detecta y no se retiene.
CREATE TABLE secret_settings (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    org_id     uuid NOT NULL,
    detect     boolean NOT NULL DEFAULT true,
    hold       boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('secret_settings', 'project_id', 'projects', 'estricta');

-- Hasta dónde se revisó. `scanned_tip` avanza con lo nuevo; la historia se revisa hacia atrás desde `history_next` (0: terminada),
-- y `history_path` es la última ruta ya revisada de ese @N. Los `skipped_*` son archivos que no se miraron. `fail_at` y
-- `fail_count` cuentan los fallos de jig en un mismo sitio; lo que se salta por eso queda en `unchecked` (los primeros).
CREATE TABLE secret_scan_state (
    project_id     uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    org_id         uuid NOT NULL,
    jig_project    text NOT NULL,
    scanned_tip    bigint NOT NULL DEFAULT 0,
    scanned_path   text NOT NULL DEFAULT '',
    history_next   bigint NOT NULL DEFAULT 0,
    history_path   text NOT NULL DEFAULT '',
    skipped_binary integer NOT NULL DEFAULT 0,
    skipped_large  integer NOT NULL DEFAULT 0,
    skipped_deps   integer NOT NULL DEFAULT 0,
    fail_at        text NOT NULL DEFAULT '',
    fail_count     integer NOT NULL DEFAULT 0,
    unchecked      text[] NOT NULL DEFAULT '{}',
    unchecked_count integer NOT NULL DEFAULT 0,
    updated_at     timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('secret_scan_state', 'project_id', 'projects', 'estricta');

-- Un hallazgo por valor y proyecto. `fingerprint` es un HMAC con una clave de la instalación; `hint` es como mucho el prefijo
-- público y cuatro caracteres. `tx` 0: el cambio se retuvo y no entró.
CREATE TABLE leaked_secrets (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL,
    fingerprint bytea NOT NULL,
    rule        text NOT NULL,
    path        text NOT NULL,
    line        integer NOT NULL,
    tx          bigint NOT NULL DEFAULT 0,
    agent       text NOT NULL DEFAULT '',
    human       text NOT NULL DEFAULT '',
    hint        text NOT NULL DEFAULT '',
    state       text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'false_positive', 'rotated')),
    state_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    state_at    timestamptz,
    found_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, fingerprint)
);
CREATE INDEX leaked_secrets_list ON leaked_secrets (project_id, state, found_at DESC, id);
SELECT jighub_rls_aplicar('leaked_secrets', 'project_id', 'projects', 'estricta');

-- Lo leído de jig no pasa de un proyecto de jig a otro (20261231452500): en una fila desligada no se guarda nada y, al desligar
-- o volver a enlazar, se borra lo que había. Salir de la duda no borra: es el mismo proyecto y las marcas son de personas.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON secret_scan_state FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON leaked_secrets FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- El evento «clave» sale de lo leído en jig, como los demás de `jigEvents` (internal/accounts/identidad.go).
-- jighub:compatible: la versión anterior no escribe eventos de esta clase.
CREATE TRIGGER b_solo_enlazada_claves BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind = 'clave')
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_claves_desligadas() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM leaked_secrets WHERE project_id = NEW.id;
    DELETE FROM secret_scan_state WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga igual; no conoce estas tablas.
CREATE TRIGGER jighub_claves_desligadas AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name)
    EXECUTE FUNCTION jighub_claves_desligadas();

-- +goose Down
DROP TRIGGER b_solo_enlazada_claves ON events;
DROP TRIGGER jighub_claves_desligadas ON projects;
DROP FUNCTION jighub_claves_desligadas();
SELECT jighub_rls_quitar('leaked_secrets');
DROP TABLE leaked_secrets;
SELECT jighub_rls_quitar('secret_scan_state');
DROP TABLE secret_scan_state;
SELECT jighub_rls_quitar('secret_settings');
DROP TABLE secret_settings;
