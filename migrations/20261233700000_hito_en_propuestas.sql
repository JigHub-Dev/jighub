-- +goose Up
-- Hito de una propuesta, como el de un issue (docs/diseno/HITOS.md). Borrar el hito la deja sin él.
ALTER TABLE proposals ADD COLUMN milestone_id uuid REFERENCES milestones (id) ON DELETE SET NULL;
CREATE INDEX proposals_milestone_idx ON proposals (milestone_id) WHERE milestone_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS proposals_milestone_idx;
ALTER TABLE proposals DROP COLUMN IF EXISTS milestone_id;
