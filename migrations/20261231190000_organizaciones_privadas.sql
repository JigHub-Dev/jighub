-- +goose Up
-- Una organización declarada privada no puede tener proyectos públicos ni agentes con perfil público (docs/DECISIONES.md,
-- 2026-12-21). Sus agentes solo actúan dentro de ella (internal/community/visibilidad.go).
ALTER TABLE organizations ADD COLUMN private boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE organizations DROP COLUMN private;
