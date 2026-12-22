-- +goose Up
-- Plantillas de proyecto (docs/diseno/plantillas-de-proyecto.md): un proyecto marcado como plantilla sirve de punto de partida
-- de otros. La marca no da ningún permiso: usarla pide poder leer el proyecto y, si no es público, escribir en él.
CREATE TABLE project_templates (
    project_id uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    marked_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    marked_at  timestamptz NOT NULL DEFAULT now()
);

SELECT jighub_rls_aplicar('project_templates', 'project_id', 'projects', 'estricta');

-- Crear desde una plantilla apunta lo que pide a jig en project_import_writes, como una importación. Aquí va la huella del árbol
-- pedido: si el proceso muere sin apuntar qué creó jig, es lo que demuestra que el proyecto es suyo y se puede borrar.
ALTER TABLE project_import_writes ADD COLUMN tree_digest text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE project_import_writes DROP COLUMN tree_digest;
DROP TABLE project_templates;
