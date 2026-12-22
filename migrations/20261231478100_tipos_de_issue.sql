-- +goose Up
-- jighub:compatible: dos tablas nuevas y una columna que puede quedar vacía; la versión anterior no las lee ni las escribe.
-- Tipos de issue de una organización (docs/diseno/TIPOS-DE-ISSUE.md). Unos pocos, con color; cada issue tiene uno o ninguno.
-- Borrar un tipo deja sus issues sin tipo.
CREATE TABLE issue_types (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name       text        NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 30 AND name !~ '[",:\r\n\t]'),
    color      text        NOT NULL CHECK (color ~ '^[0-9a-f]{6}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX issue_types_org_name_key ON issue_types (org_id, lower(name));
SELECT jighub_rls_aplicar('issue_types', NULL, NULL, 'estricta');

-- Los tipos de fábrica ya se sembraron (si alguien los borra todos, no vuelven). La fila además se bloquea al crear uno, para
-- que el tope valga con dos a la vez.
CREATE TABLE issue_types_seeded (
    org_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE
);
SELECT jighub_rls_aplicar('issue_types_seeded', NULL, NULL, 'estricta');

ALTER TABLE issues ADD COLUMN type_id uuid REFERENCES issue_types (id) ON DELETE SET NULL;
CREATE INDEX issues_type_idx ON issues (type_id) WHERE type_id IS NOT NULL;

-- +goose Down
DROP INDEX issues_type_idx;
ALTER TABLE issues DROP COLUMN type_id;
SELECT jighub_rls_quitar('issue_types_seeded');
DROP TABLE issue_types_seeded;
SELECT jighub_rls_quitar('issue_types');
DROP TABLE issue_types;
