-- +goose Up
-- Un solo ajuste explícito: cada organización es pública o privada, y privada por defecto (docs/DECISIONES.md, 2026-12-21).
-- Deja de deducirse nada de sus proyectos. La que hoy tiene algo público (un proyecto o un tablero público, una página de
-- patrocinio activa o una colección en Explorar) queda pública; el resto, privada. Los agentes de una privada no tienen perfil
-- público: se apaga el que estuviera encendido y no se veía, para que no aparezca solo si la organización se hace pública.
SELECT set_config('jighub.bypass', 'on', true);
ALTER TABLE organizations ALTER COLUMN private SET DEFAULT true;
UPDATE organizations o SET private = NOT (
       EXISTS (SELECT 1 FROM projects p WHERE p.org_id = o.id AND p.visibility = 'public')
    OR EXISTS (SELECT 1 FROM boards b WHERE b.org_id = o.id AND b.visibility = 'public')
    OR EXISTS (SELECT 1 FROM sponsor_profiles s WHERE s.org_id = o.id AND s.active)
    OR EXISTS (SELECT 1 FROM collections c WHERE c.org_id = o.id));
UPDATE users SET agent_public = false
WHERE kind = 'agent' AND agent_public AND responsible_org_id IN (SELECT id FROM organizations WHERE private);

-- +goose Down
ALTER TABLE organizations ALTER COLUMN private SET DEFAULT false;
