-- +goose Up
-- Relevo de un incidente: quién dentro de la cuenta lo tiene (su nombre en jig) y la última señal de vida. Una toma sin
-- señales durante el plazo (internal/incidentes, Plazo) la puede relevar otro.
ALTER TABLE incident_owners ADD COLUMN agent text NOT NULL DEFAULT '';
ALTER TABLE incident_owners ADD COLUMN renewed_at timestamptz NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE incident_owners DROP COLUMN renewed_at;
ALTER TABLE incident_owners DROP COLUMN agent;
