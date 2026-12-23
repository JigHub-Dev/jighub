-- +goose Up
-- Etiquetas automáticas por ruta en las propuestas: las reglas del proyecto (una por línea, «patrón = etiqueta») y las que
-- jighub ya puso una vez en cada propuesta, para no deshacer lo que una persona quitó.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior la ignora.
ALTER TABLE proposal_settings ADD COLUMN label_rules text NOT NULL DEFAULT '' CHECK (char_length(label_rules) <= 8000);

-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE proposal_auto_labels (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number     integer     NOT NULL,
    label_id   uuid        NOT NULL,
    at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, number, label_id),
    FOREIGN KEY (project_id, number) REFERENCES proposals (project_id, number) ON DELETE CASCADE
);
SELECT jighub_rls_aplicar('proposal_auto_labels', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('proposal_auto_labels');
DROP TABLE proposal_auto_labels;
ALTER TABLE proposal_settings DROP COLUMN label_rules;
