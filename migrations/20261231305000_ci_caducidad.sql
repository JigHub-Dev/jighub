-- +goose Up
-- Las políticas de identidad de CI caducan (docs/CUENTAS-Y-PERMISOS.md, «Identidad de CI»): a los 90 días, o antes si quien
-- responde por ellas se va, hay que confirmarlas. Las que ya había cuentan desde ahora.
ALTER TABLE trust_policies ADD COLUMN expires_at timestamptz NOT NULL DEFAULT (now() + interval '90 days');

-- +goose Down
ALTER TABLE trust_policies DROP COLUMN expires_at;
