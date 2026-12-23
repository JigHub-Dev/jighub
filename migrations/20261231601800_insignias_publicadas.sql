-- +goose Up
-- Insignias que solo se sirven si una persona las publica (docs/diseno/RESULTADOS-DE-ANALISIS.md, «Insignias publicadas»):
-- cobertura, propuestas abiertas y, en un proyecto que no se ve sin cuenta, el verde del tronco. Sin filas no se publica nada.
-- Solo tablas nuevas.
CREATE TABLE project_badge (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    badge      text        NOT NULL CHECK (badge IN ('cobertura', 'propuestas', 'verde')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, badge)
);
SELECT jighub_rls_aplicar('project_badge', 'project_id', 'projects', 'estricta');

-- La clave con la que se ven las insignias publicadas de un proyecto que no es público. Solo sirve para esas imágenes; se
-- guarda su SHA-256, nunca la clave.
CREATE TABLE project_badge_key (
    project_id uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    key_hash   bytea       NOT NULL CHECK (octet_length(key_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_badge_key', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_badge_key');
DROP TABLE project_badge_key;
SELECT jighub_rls_quitar('project_badge');
DROP TABLE project_badge;
