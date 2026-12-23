-- +goose Up
-- Antes de que más gente vea un proyecto se mira toda su historia, la de todos los troncos (internal/claves/abrir.go).

-- El tronco donde está el hallazgo; '' es `principal`. Cada tronco numera sus cambios por su cuenta.
ALTER TABLE leaked_secrets ADD COLUMN trunk text NOT NULL DEFAULT '';
-- Hasta dónde se miró cada uno de los demás troncos: {"nombre": {"tx": N, "path": "..."}}.
ALTER TABLE secret_scan_state ADD COLUMN trunk_scans jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE secret_scan_state DROP COLUMN trunk_scans;
ALTER TABLE leaked_secrets DROP COLUMN trunk;
