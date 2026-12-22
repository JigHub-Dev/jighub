-- +goose Up
-- Cómo se agrupan por etiqueta las notas generadas de una versión (internal/releases/agrupar.go): qué etiquetas forman sección,
-- en qué orden, y cuáles dejan un cambio fuera. Sin fila, las secciones de omisión.
-- jighub:compatible: una tabla nueva; la versión anterior no la conoce.
CREATE TABLE release_note_settings (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    -- [{"title","labels":[]}], en el orden en que salen. Vacío: las de omisión.
    sections   jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(sections) = 'array' AND octet_length(sections::text) <= 40000),
    exclude    text[] NOT NULL DEFAULT '{}' CHECK (cardinality(exclude) <= 20),
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('release_note_settings', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('release_note_settings');
DROP TABLE release_note_settings;
