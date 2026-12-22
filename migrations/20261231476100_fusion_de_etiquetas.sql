-- +goose Up
-- Fusionar etiquetas (docs/diseno/etiquetas-de-organizacion-y-fusion.md): la de destino recuerda el nombre de la que absorbió,
-- para que lo que la nombra y no es del proyecto (webhooks de la organización, vistas de tableros, plantillas) la siga encontrando.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE label_merges (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    old_name   text NOT NULL CHECK (char_length(old_name) BETWEEN 1 AND 50),
    label_id   uuid NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    merged_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX label_merges_name_key ON label_merges (project_id, lower(old_name));
CREATE INDEX label_merges_label_idx ON label_merges (label_id);
SELECT jighub_rls_aplicar('label_merges', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('label_merges');
DROP TABLE label_merges;
