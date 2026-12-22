-- +goose Up
-- Automatizaciones sencillas de issues y tableros (docs/diseno/AUTOMATIZACIONES.md): reglas por proyecto con parejas cerradas
-- de disparo y acción, sin código. No guardan nombres de personas ni títulos.
-- jighub:compatible: tablas nuevas; el binario anterior no las lee ni las escribe.
CREATE TABLE automation_rules (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trigger          text NOT NULL CHECK (trigger IN ('labeled', 'closed', 'stale')),
    action           text NOT NULL CHECK (action IN ('assign', 'move', 'archive', 'notify')),
    label_id         uuid REFERENCES labels (id) ON DELETE SET NULL,
    stale_days       integer CHECK (stale_days BETWEEN 1 AND 365),
    -- A quién asigna: la cuenta, o el nombre de un agente que no tiene cuenta.
    assignee_user_id uuid REFERENCES users (id) ON DELETE SET NULL,
    assignee_agent   text NOT NULL DEFAULT '' CHECK (char_length(assignee_agent) <= 100),
    board_id         uuid REFERENCES boards (id) ON DELETE SET NULL,
    field_id         uuid REFERENCES board_fields (id) ON DELETE SET NULL,
    option_id        uuid REFERENCES board_options (id) ON DELETE SET NULL,
    -- La regla actúa con los permisos de esta cuenta, que se comprueban en cada pasada.
    created_by       uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    enabled          boolean NOT NULL DEFAULT true,
    -- Código fijo de por qué se apagó sola; vacío si la pausó una persona o está encendida.
    disabled_reason  text NOT NULL DEFAULT '' CHECK (char_length(disabled_reason) <= 40),
    -- Con qué token se creó o se encendió (vacío: con una sesión) y lo que alcanzaba entonces; en cada pasada vale lo más estrecho.
    token_kind       text NOT NULL DEFAULT '' CHECK (token_kind IN ('', 'pat', 'oauth')),
    token_ref        uuid, -- api_tokens.id o oauth_grants.id; sin clave ajena: si desaparece, la regla se apaga
    token_perms      text[],
    token_projects   uuid[],
    token_orgs       uuid[],
    -- Un token borrado nunca deja la regla «sin límite»: la clase queda aparte de la referencia y no pueden ir sueltas.
    CONSTRAINT automation_rules_token CHECK ((token_kind = '') = (token_ref IS NULL)),
    -- «labeled» y «closed» ignoran lo anterior a since; seen_until es hasta dónde llegó la última pasada.
    since            timestamptz NOT NULL DEFAULT now(),
    seen_until       timestamptz NOT NULL DEFAULT now(),
    checked_at       timestamptz,
    scanned_at       timestamptz, -- última vez que se buscaron issues (las de «sin actividad», cada hora)
    throttled_at     timestamptz,
    CONSTRAINT automation_rules_pair CHECK (
        (trigger = 'labeled' AND action IN ('assign', 'move'))
        OR (trigger = 'closed' AND action = 'archive')
        OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL))
);
CREATE INDEX automation_rules_project_idx ON automation_rules (project_id);
CREATE INDEX automation_rules_due_idx ON automation_rules (checked_at) WHERE enabled;
SELECT jighub_rls_aplicar('automation_rules', 'project_id', 'projects', 'estricta');

-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE automation_runs (
    id           bigserial PRIMARY KEY,
    -- NULL: la regla se borró. La línea se queda: sigue en el registro y contando para los topes.
    rule_id      uuid REFERENCES automation_rules (id) ON DELETE SET NULL,
    action       text NOT NULL CHECK (action IN ('assign', 'move', 'archive', 'notify')),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_number integer NOT NULL,
    -- Qué vez fue (la etiqueta puesta, el cierre o la parada): una regla actúa una sola vez por cada una.
    event_key    text NOT NULL CHECK (char_length(event_key) <= 40),
    result       text NOT NULL CHECK (result IN ('pending', 'done', 'failed')),
    code         text NOT NULL DEFAULT '' CHECK (char_length(code) <= 40),
    at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT automation_runs_once UNIQUE (rule_id, issue_number, event_key)
);
CREATE INDEX automation_runs_rule_idx ON automation_runs (rule_id, at);
CREATE INDEX automation_runs_project_idx ON automation_runs (project_id, at);
CREATE INDEX automation_runs_at_idx ON automation_runs (at); -- para vaciar lo que vence
SELECT jighub_rls_aplicar('automation_runs', 'project_id', 'projects', 'estricta');

-- Archivado en el tablero: sale de las vistas y vuelve si el issue se reabre.
-- jighub:compatible: columna nueva que admite nulos; el binario anterior la ignora y sigue enseñando el ítem.
ALTER TABLE board_items ADD COLUMN archived_at timestamptz;

-- El aviso de issue parado.
-- jighub:compatible: solo admite un valor más.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite un valor más; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm', 'stale'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'stale';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok',
                    'purge_request', 'purge_confirm'));
ALTER TABLE board_items DROP COLUMN archived_at;
SELECT jighub_rls_quitar('automation_runs');
DROP TABLE automation_runs;
SELECT jighub_rls_quitar('automation_rules');
DROP TABLE automation_rules;
