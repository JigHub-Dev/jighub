-- +goose Up
-- Reglas automáticas (docs/diseno/AUTOMATIZACIONES.md): también «se abre un issue» y «entra un cambio que lo arregla», y la
-- acción «etiquetar».
-- jighub:compatible: columna nueva que admite nulos; el binario anterior la ignora.
ALTER TABLE automation_rules ADD COLUMN add_label_id uuid REFERENCES labels (id) ON DELETE SET NULL;

-- jighub:compatible: solo admite más valores.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_trigger_check;
-- jighub:compatible: solo admite más valores; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_trigger_check
    CHECK (trigger IN ('labeled', 'closed', 'stale', 'opened', 'fixed'));
-- jighub:compatible: solo admite más valores.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
-- jighub:compatible: solo admite más valores; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label'));
-- jighub:compatible: solo admite más parejas.
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
-- jighub:compatible: solo admite más parejas; las de la versión anterior siguen entrando.
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger IN ('labeled', 'opened', 'fixed') AND action IN ('assign', 'move', 'label'))
    OR (trigger = 'closed' AND action IN ('assign', 'move', 'label', 'archive'))
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));

-- jighub:compatible: solo admite un valor más.
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
-- jighub:compatible: solo admite un valor más; lo que la versión anterior escribe sigue entrando.
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check
    CHECK (action IN ('assign', 'move', 'archive', 'notify', 'label'));

-- +goose Down
DELETE FROM automation_runs WHERE action = 'label';
DELETE FROM automation_rules WHERE trigger IN ('opened', 'fixed') OR action = 'label'
    OR (trigger = 'closed' AND action <> 'archive');
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_action_check;
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_action_check CHECK (action IN ('assign', 'move', 'archive', 'notify'));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_pair;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_pair CHECK (
    (trigger = 'labeled' AND action IN ('assign', 'move'))
    OR (trigger = 'closed' AND action = 'archive')
    OR (trigger = 'stale' AND action = 'notify' AND stale_days IS NOT NULL));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_action_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_action_check CHECK (action IN ('assign', 'move', 'archive', 'notify'));
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_trigger_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_trigger_check CHECK (trigger IN ('labeled', 'closed', 'stale'));
ALTER TABLE automation_rules DROP COLUMN add_label_id;
