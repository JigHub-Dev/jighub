-- +goose Up
-- Un agente no suma a nadie a un equipo: lo pide y lo acepta una persona. requested_by es quién lo pidió; vacío, la propia
-- persona (todo lo que había). Si la cuenta que pidió desaparece, su petición se va con ella.
-- jighub:compatible: una columna nueva que admite nulos; la versión anterior la pasa por alto.
ALTER TABLE team_join_requests ADD COLUMN requested_by uuid REFERENCES users (id) ON DELETE CASCADE;
CREATE INDEX team_join_requests_requested_by_idx ON team_join_requests (requested_by, org_id) WHERE requested_by IS NOT NULL;

-- +goose Down
DROP INDEX team_join_requests_requested_by_idx;
ALTER TABLE team_join_requests DROP COLUMN requested_by;
