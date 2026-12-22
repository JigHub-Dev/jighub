-- +goose Up
-- Nadie queda como dueña de una organización por decisión de otro: se le propone y lo acepta. Y una organización solo sale en
-- el perfil de una persona si ella lo activa (docs/CUENTAS-Y-PERMISOS.md, «Sumar a alguien por su nombre»).
SELECT set_config('jighub.bypass', 'on', true);

ALTER TABLE org_members ADD COLUMN owner_offered_at timestamptz;
ALTER TABLE org_members ADD COLUMN owner_offered_by uuid REFERENCES users (id) ON DELETE SET NULL;
ALTER TABLE org_members ADD COLUMN on_profile boolean NOT NULL DEFAULT false;

-- Las que la persona creó siguen en su perfil (las anteriores a org_origins se reconocen por la auditoría).
UPDATE org_members m SET on_profile = true
 WHERE EXISTS (SELECT 1 FROM org_origins o WHERE o.organization_id = m.org_id AND o.created_by = m.user_id)
    OR EXISTS (SELECT 1 FROM audit_events a WHERE a.org_id = m.org_id AND a.actor_id = m.user_id AND a.action = 'org.created');

-- Quién salió por su cuenta vive en la organización, para que valga también con quien SCIM nunca enlazó. La columna anterior
-- (scim_resources.left_by_self) ya no se lee ni se escribe; se copia lo que tuviera.
ALTER TABLE organizations ADD COLUMN left_by_self uuid[] NOT NULL DEFAULT '{}';
UPDATE organizations o SET left_by_self = ARRAY(SELECT r.user_id FROM scim_resources r WHERE r.org_id = o.id AND r.kind = 'user' AND r.left_by_self AND r.user_id IS NOT NULL)
 WHERE EXISTS (SELECT 1 FROM scim_resources r WHERE r.org_id = o.id AND r.left_by_self);

-- +goose Down
ALTER TABLE organizations DROP COLUMN left_by_self;
ALTER TABLE org_members DROP COLUMN on_profile;
ALTER TABLE org_members DROP COLUMN owner_offered_by;
ALTER TABLE org_members DROP COLUMN owner_offered_at;
