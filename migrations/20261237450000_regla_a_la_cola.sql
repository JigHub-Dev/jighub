-- +goose Up
-- Reglas automáticas (docs/diseno/AUTOMATIZACIONES.md): la acción «a la cola de agentes» al poner una etiqueta, con su
-- prioridad. La regla no da poder: solo entra lo que etiquetó una persona que hoy podría ponerlo en la cola a mano.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la nombra.
ALTER TABLE automation_rules ADD COLUMN queue_priority smallint NOT NULL DEFAULT 0 CHECK (queue_priority BETWEEN -1 AND 1);

-- jighub:compatible: solo admite un valor más.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue'));
-- jighub:compatible: solo admite una pareja más.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
-- jighub:compatible: solo admite una pareja más; las de la versión anterior siguen entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger IN ('labeled', 'opened', 'fixed') AND action IN ('assign', 'move', 'label'))
    OR (trigger = 'labeled' AND action = 'queue')
    OR (trigger = 'closed' AND action IN ('assign', 'move', 'label', 'archive'))
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));

-- jighub:compatible: solo admite un valor más.
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue'));

-- +goose Down
DELETE FROM automation_runs WHERE action = 'queue';
DELETE FROM automation_rules WHERE action = 'queue';
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label'));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger IN ('labeled', 'opened', 'fixed') AND action IN ('assign', 'move', 'label'))
    OR (trigger = 'closed' AND action IN ('assign', 'move', 'label', 'archive'))
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label'));
ALTER TABLE automation_rules DROP COLUMN queue_priority;
