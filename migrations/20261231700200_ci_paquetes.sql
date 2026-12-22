-- +goose Up
-- Una política de confianza de CI puede dar los alcances de paquetes (publicar desde CI).

-- jighub:compatible: solo amplía los valores admitidos; la versión anterior ignora los que no conoce
ALTER TABLE trust_policies DROP CONSTRAINT trust_policies_permissions_known;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE trust_policies ADD CONSTRAINT trust_policies_permissions_known CHECK (
    cardinality(permissions) BETWEEN 1 AND 8
    AND permissions <@ ARRAY['project.read', 'project.comment', 'project.propose', 'project.land', 'project.checks', 'project.deploy', 'package.read', 'package.publish']::text[]) NOT VALID;
ALTER TABLE trust_policies VALIDATE CONSTRAINT trust_policies_permissions_known;

-- +goose Down
UPDATE trust_policies SET permissions = array_remove(array_remove(permissions, 'package.read'), 'package.publish');
DELETE FROM trust_policies WHERE cardinality(permissions) = 0;
ALTER TABLE trust_policies DROP CONSTRAINT trust_policies_permissions_known;
ALTER TABLE trust_policies ADD CONSTRAINT trust_policies_permissions_known CHECK (
    cardinality(permissions) BETWEEN 1 AND 6
    AND permissions <@ ARRAY['project.read', 'project.comment', 'project.propose', 'project.land', 'project.checks', 'project.deploy']::text[]) NOT VALID;
