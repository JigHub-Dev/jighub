-- +goose Up
-- Reglas automáticas (docs/diseno/AUTOMATIZACIONES.md): la acción «ponerle fecha límite» a N días (los plazos de atención de
-- Linear), al abrirse o al ponerle una etiqueta. Los días van en `stale_days`, que ya era el plazo de la regla.
-- jighub:compatible: solo admite un valor más.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue', 'due'));
-- jighub:compatible: solo admite una pareja más.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
-- jighub:compatible: solo admite una pareja más; las de la versión anterior siguen entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger IN ('labeled', 'opened', 'fixed') AND action IN ('assign', 'move', 'label'))
    OR (trigger = 'labeled' AND action = 'queue')
    OR (trigger IN ('labeled', 'opened') AND action = 'due' AND stale_days IS NOT NULL)
    OR (trigger = 'closed' AND action IN ('assign', 'move', 'label', 'archive'))
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));

-- jighub:compatible: solo admite un valor más.
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue', 'due'));

-- +goose Down
DELETE FROM automation_runs WHERE action = 'due';
DELETE FROM automation_rules WHERE action = 'due';
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue'));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger IN ('labeled', 'opened', 'fixed') AND action IN ('assign', 'move', 'label'))
    OR (trigger = 'labeled' AND action = 'queue')
    OR (trigger = 'closed' AND action IN ('assign', 'move', 'label', 'archive'))
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label', 'queue'));
