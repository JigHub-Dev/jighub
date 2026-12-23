-- Un límite temporal de interacción de toda la organización que vence solo también se avisa en sus proyectos (mismo evento y
-- webhook que al quitarlo). La columna dice de cuáles ya se ocupó la tarea periódica.
-- jighub:compatible: solo una columna que admite nulos y un índice; la versión anterior la pasa por alto.
-- +goose Up
ALTER TABLE org_interaction_limits ADD COLUMN expiry_notified_at timestamptz;
CREATE INDEX org_interaction_limits_por_avisar_idx ON org_interaction_limits (expires_at) WHERE lifted_at IS NULL AND expiry_notified_at IS NULL;

-- +goose Down
-- jighub:corte: solo se pierde qué vencimientos ya se avisaron.
DROP INDEX org_interaction_limits_por_avisar_idx;
ALTER TABLE org_interaction_limits DROP COLUMN expiry_notified_at;
