-- +goose Up
-- Roles propios de una organización (docs/diseno/roles-propios.md): un nombre, un rol de base y algunos permisos sueltos de
-- proyecto. La restricción repite la lista de authz.CustomGrantable: nada de dueño ni de solo personas entra aquí.
CREATE TABLE org_custom_roles (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    base_role   text NOT NULL CHECK (base_role IN ('reader', 'contributor', 'maintainer')),
    permissions text[] NOT NULL CHECK (cardinality(permissions) BETWEEN 1 AND 6 AND permissions <@ ARRAY[
        'project.wiki', 'project.land', 'project.checks', 'project.deploy', 'project.approve', 'package.publish']::text[]),
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, org_id)
);
CREATE UNIQUE INDEX org_custom_roles_nombre_idx ON org_custom_roles (org_id, lower(name));
SELECT jighub_rls_aplicar('org_custom_roles', NULL, NULL, 'estricta');

-- El rol propio de un acceso. `role` guarda la base; al borrar el rol propio la fila se queda en ella.
ALTER TABLE project_roles ADD COLUMN IF NOT EXISTS custom_role_id uuid;
-- jighub:compatible: la columna es nueva y toda nula; la versión anterior no la escribe
ALTER TABLE project_roles ADD CONSTRAINT project_roles_custom_role_fkey
    FOREIGN KEY (custom_role_id, org_id) REFERENCES org_custom_roles (id, org_id) ON DELETE SET NULL (custom_role_id);
CREATE INDEX project_roles_custom_role_idx ON project_roles (custom_role_id) WHERE custom_role_id IS NOT NULL;

-- Cambiar el rol de un acceso, venga de donde venga, le quita el rol propio: el que lo cambia no está dando aquel.
-- +goose StatementBegin
CREATE FUNCTION jighub_rol_propio_al_cambiar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.role IS DISTINCT FROM OLD.role AND NEW.custom_role_id IS NOT DISTINCT FROM OLD.custom_role_id THEN
        NEW.custom_role_id := NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin roles propios la columna es nula y no cambia nada
CREATE TRIGGER jighub_rol_propio_al_cambiar BEFORE UPDATE OF role ON project_roles
    FOR EACH ROW EXECUTE FUNCTION jighub_rol_propio_al_cambiar();

-- +goose Down
DROP TRIGGER jighub_rol_propio_al_cambiar ON project_roles;
DROP FUNCTION jighub_rol_propio_al_cambiar();
ALTER TABLE project_roles DROP COLUMN custom_role_id;
SELECT jighub_rls_quitar('org_custom_roles');
DROP TABLE org_custom_roles;
