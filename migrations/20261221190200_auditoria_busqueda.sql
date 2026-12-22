-- +goose Up
-- Búsqueda de la auditoría por recurso (tipo e id) dentro de un rango de fechas. Los filtros por organización, actor y acción
-- ya tienen índice (audit_events_org_idx, _actor_idx, _action_idx); el índice de una tabla particionada se crea en cada partición.
CREATE INDEX audit_events_resource_idx ON audit_events (resource_kind, resource_id, at DESC);

-- +goose Down
DROP INDEX audit_events_resource_idx;
