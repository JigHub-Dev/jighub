-- +goose Up
-- De qué proyecto salió cada versión de una propuesta, y si era de otra organización. `source_outside` no se borra con las
-- versiones siguientes ni con el proyecto de origen: una propuesta que tuvo contenido de fuera sigue pidiendo aprobación para
-- correr sus pruebas (proposals.mayRun). De las versiones de antes solo se sabe el origen con que se creó la propuesta.
ALTER TABLE proposal_revisions ADD COLUMN source_project_id uuid REFERENCES projects (id) ON DELETE SET NULL,
    ADD COLUMN source_outside boolean NOT NULL DEFAULT false;
CREATE INDEX proposal_revisions_source_idx ON proposal_revisions (source_project_id) WHERE source_project_id IS NOT NULL;

SELECT set_config('jighub.bypass', 'on', true);
UPDATE proposal_revisions r SET source_project_id = p.source_project_id,
    source_outside = NOT EXISTS (SELECT 1 FROM projects s, projects d
        WHERE s.id = p.source_project_id AND d.id = p.project_id AND s.org_id = d.org_id)
FROM proposals p
WHERE p.id = r.proposal_id AND p.source_from_tx IS NOT NULL;
SELECT set_config('jighub.bypass', 'off', true);

-- +goose Down
DROP INDEX proposal_revisions_source_idx;
ALTER TABLE proposal_revisions DROP COLUMN source_outside, DROP COLUMN source_project_id;
