-- +goose Up
-- Perfiles con README propio y elementos fijados (docs/diseno/COMUNIDAD.md §5, docs/COMUNIDAD-WEB.md).
-- Fuente del README, una sola regla: si existe el proyecto `perfil` de la cuenta (el de la organización, o el de la organización
-- que se llama como la persona y de la que es miembro), manda su README.md versionado con @N. Si no existe, se usa este campo.

ALTER TABLE users
    ADD COLUMN profile_readme text NOT NULL DEFAULT '',
    ADD CONSTRAINT users_profile_readme_max CHECK (char_length(profile_readme) <= 10000);
ALTER TABLE organizations
    ADD COLUMN profile_readme text NOT NULL DEFAULT '',
    ADD CONSTRAINT organizations_profile_readme_max CHECK (char_length(profile_readme) <= 10000);

-- Hasta 6 proyectos públicos que una persona, un agente o una organización fija en su perfil, en orden (position 0 a 5).
CREATE TABLE profile_pins (
    owner_user_id uuid REFERENCES users (id) ON DELETE CASCADE,
    owner_org_id  uuid REFERENCES organizations (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    position      smallint NOT NULL CHECK (position BETWEEN 0 AND 5),
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT profile_pins_one_owner CHECK (num_nonnulls(owner_user_id, owner_org_id) = 1)
);
CREATE UNIQUE INDEX profile_pins_user_pos ON profile_pins (owner_user_id, position) WHERE owner_user_id IS NOT NULL;
CREATE UNIQUE INDEX profile_pins_user_proj ON profile_pins (owner_user_id, project_id) WHERE owner_user_id IS NOT NULL;
CREATE UNIQUE INDEX profile_pins_org_pos ON profile_pins (owner_org_id, position) WHERE owner_org_id IS NOT NULL;
CREATE UNIQUE INDEX profile_pins_org_proj ON profile_pins (owner_org_id, project_id) WHERE owner_org_id IS NOT NULL;
CREATE INDEX profile_pins_project_idx ON profile_pins (project_id);

-- +goose Down
DROP TABLE profile_pins;
ALTER TABLE organizations DROP CONSTRAINT organizations_profile_readme_max, DROP COLUMN profile_readme;
ALTER TABLE users DROP CONSTRAINT users_profile_readme_max, DROP COLUMN profile_readme;
