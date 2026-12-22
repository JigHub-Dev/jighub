-- +goose Up
-- Listas de organización y orden dentro de una lista (docs/COMUNIDAD-WEB.md, «Perfil completo»). Una lista es de una cuenta o de una
-- organización, nunca de las dos; las de una organización son siempre públicas. Con org_id entran en el aislamiento por organización en modo
-- «compartida»: las de una persona (org_id nulo) se ven desde cualquier contexto, las de una organización solo desde el suyo.
SELECT set_config('jighub.bypass', 'on', true);

ALTER TABLE project_lists ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE project_lists ADD COLUMN org_id uuid REFERENCES organizations (id) ON DELETE CASCADE;
ALTER TABLE project_lists ADD CONSTRAINT project_lists_dueno CHECK ((user_id IS NULL) <> (org_id IS NULL));
ALTER TABLE project_lists ADD CONSTRAINT project_lists_org_publica CHECK (org_id IS NULL OR is_public);
CREATE UNIQUE INDEX project_lists_org_slug_key ON project_lists (org_id, slug) WHERE org_id IS NOT NULL;
SELECT jighub_rls_aplicar('project_lists', NULL, NULL, 'compartida');

-- Orden elegido por quien administra la lista: menor va primero. Las que ya existen conservan el suyo (lo último añadido, primero).
ALTER TABLE project_list_items ADD COLUMN position integer NOT NULL DEFAULT 0;
UPDATE project_list_items i SET position = o.pos
FROM (SELECT list_id, project_id, row_number() OVER (PARTITION BY list_id ORDER BY created_at DESC, project_id) AS pos FROM project_list_items) o
WHERE o.list_id = i.list_id AND o.project_id = i.project_id;

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
ALTER TABLE project_list_items DROP COLUMN position;
SELECT jighub_rls_quitar('project_lists');
DELETE FROM project_lists WHERE org_id IS NOT NULL;
DROP INDEX project_lists_org_slug_key;
ALTER TABLE project_lists DROP CONSTRAINT project_lists_org_publica;
ALTER TABLE project_lists DROP CONSTRAINT project_lists_dueno;
ALTER TABLE project_lists DROP COLUMN org_id;
ALTER TABLE project_lists ALTER COLUMN user_id SET NOT NULL;
